package main

// Fork (S5b drive): `orbit drive import-wellrox-cloud` (cli.rs drive, drive_import.rs) and the internal commands
// of the file parser's child process (`orbit parse-file`, `orbit patch-xlsx`, file_parse.rs). The server starts
// the children with exactly these names first and an empty environment, so they run before any option or
// configuration is read.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/coollabsio/orbit/server/internal/drive"
	"github.com/coollabsio/orbit/server/internal/fileparse"
	"github.com/coollabsio/orbit/server/internal/improvements"
	"github.com/coollabsio/orbit/server/internal/platform/backup"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/id"
	"github.com/coollabsio/orbit/server/internal/platform/objectstorage"
	"github.com/coollabsio/orbit/server/internal/platform/timestamp"
)

func init() {
	// Only while no Orbit serves this database, also for a dry run: it makes the same transaction and rolls it
	// back.
	forkCommands["drive"] = forkSpec{run: runDriveCommand, exclusive: true}
	if len(os.Args) < 2 {
		return
	}
	var err error
	switch os.Args[1] {
	case "parse-file":
		err = fileparse.RunChild(os.Args[2:])
	case "patch-xlsx":
		err = fileparse.RunPatchChild()
	default:
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// globalArgs are the global options before the fork command's name (runForkCommand's split).
func globalArgs(args []string) []string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !isFlag(arg) {
			return args[:i]
		}
		if name, _, hasValue := cutFlag(arg); !hasValue && takesGlobalValue(name) {
			i++
		}
	}
	return args
}

// runDriveCommand is `orbit drive import-wellrox-cloud --workspace <id> --d1-export <file> [--dry-run]`: adds the
// wellrox-cloud files (a `wrangler d1 export` SQL dump) to a workspace's Drive in /wellrox-cloud/. Only database
// rows: the objects stay where they are in the workspace's Drive bucket. A real run makes a backup first.
func runDriveCommand(ctx context.Context, database *db.Database, args []string) (string, error) {
	if len(args) == 0 || args[0] != "import-wellrox-cloud" {
		return "", &improvements.UsageError{Message: "error: 'orbit drive' requires a subcommand: import-wellrox-cloud"}
	}
	var workspace, export *string
	dryRun := false
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		name, value, hasValue := strings.Cut(rest[i], "=")
		switch name {
		case "--dry-run":
			if hasValue {
				return "", &improvements.UsageError{Message: "error: unexpected value for '--dry-run'"}
			}
			dryRun = true
			continue
		case "--workspace", "--d1-export":
		default:
			return "", &improvements.UsageError{Message: fmt.Sprintf("error: unexpected argument '%s' found", rest[i])}
		}
		if !hasValue {
			if i+1 >= len(rest) {
				return "", &improvements.UsageError{Message: fmt.Sprintf("error: a value is required for '%s <%s>'",
					name, strings.ToUpper(strings.ReplaceAll(strings.TrimPrefix(name, "--"), "-", "_")))}
			}
			i++
			value = rest[i]
		}
		if name == "--workspace" {
			workspace = &value
		} else {
			export = &value
		}
	}
	if workspace == nil || export == nil {
		return "", &improvements.UsageError{Message: "error: the following required arguments were not provided:\n" +
			"  --workspace <WORKSPACE>\n  --d1-export <D1_EXPORT>"}
	}
	workspaceID, err := id.Parse(*workspace)
	if err != nil {
		return "", errors.New("--workspace must be a workspace id")
	}
	global, err := parseArgs(globalArgs(os.Args[1:]))
	if err != nil {
		return "", err
	}
	cfg, err := effectiveConfig(global)
	if err != nil {
		return "", err
	}
	if !dryRun {
		service, err := backup.NewService(cfg.Data.Backups, cfg.Data.Attachments, version)
		if err != nil {
			return "", err
		}
		storage, err := backupStorage(ctx, cfg, database)
		if err != nil {
			return "", err
		}
		snapshot, err := service.WithObjectStorage(storage).WithAppKey(cfg.AppKey).Create(ctx, database)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(os.Stderr, "backup %s made before the import\n", snapshot.ID)
	}
	storage, err := objectstorage.LoadStorage(ctx, database, &cfg.Instance, cfg.AppKey)
	if err != nil {
		return "", err
	}
	bucket, err := drive.NewService(database, storage).Bucket(workspaceID)
	if err != nil {
		return "", errors.New("the workspace has no S3 bucket for Drive: connect the bucket with the wellrox-cloud " +
			"objects first")
	}
	report, err := drive.ImportWellroxCloud(ctx, database, bucket, workspaceID, *export, dryRun, timestamp.Now())
	if err != nil {
		return "", err
	}
	return report.String(), nil
}
