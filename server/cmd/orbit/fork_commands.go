package main

// Fork: commands of the Rust fork that upstream lacks (`orbit improvements`, `orbit pages`; S5 adds `drive`). Each
// runs on an open, migrated database next to a serving Orbit and never migrates it. run() asks runForkCommand
// first; a fork command takes the global options before its name and parses the rest itself.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/coollabsio/orbit/server/internal/improvements"
	"github.com/coollabsio/orbit/server/internal/pages"
	"github.com/coollabsio/orbit/server/internal/platform/db"
	"github.com/coollabsio/orbit/server/internal/platform/files"
	"github.com/coollabsio/orbit/server/internal/platform/objectstorage"
)

// forkCommand runs a fork command on the database with its own arguments and returns what to print.
type forkCommand func(ctx context.Context, database *db.Database, args []string) (string, error)

// forkSpec is a fork command and how it opens the database.
type forkSpec struct {
	run forkCommand
	// exclusive: only while no Orbit serves the database (its live documents would not see the change).
	exclusive bool
}

// forkCommands are the fork commands by name; other areas add theirs in an init().
var forkCommands = map[string]forkSpec{
	"improvements": {run: runImprovementsCommand},
	"pages":        {run: runPagesCommand, exclusive: true},
}

// runForkCommand runs args when they name a fork command; ok is false otherwise.
func runForkCommand(args []string) (code int, ok bool) {
	split := -1
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !isFlag(arg) {
			if _, known := forkCommands[arg]; known {
				split = i
			}
			break
		}
		if name, _, hasValue := cutFlag(arg); !hasValue && takesGlobalValue(name) {
			i++
		}
	}
	if split < 0 {
		return 0, false
	}
	global, err := parseArgs(args[:split])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2, true
	}
	output, err := runForkOnDatabase(global, forkCommands[args[split]], args[split+1:])
	var usage *improvements.UsageError
	switch {
	case errors.As(err, &usage):
		fmt.Fprintln(os.Stderr, usage.Message)
		return 2, true
	case err != nil:
		fmt.Fprintln(os.Stderr, failureMessage(err.Error()))
		return 1, true
	}
	if output != "" {
		fmt.Println(output)
	}
	return 0, true
}

func takesGlobalValue(name string) bool {
	switch name {
	case "--database", "--attachments", "--backups", "--attachment-max-file-bytes", "--attachment-max-request-bytes":
		return true
	}
	return false
}

func runForkOnDatabase(c *cli, command forkSpec, args []string) (string, error) {
	ctx := context.Background()
	cfg, err := effectiveConfig(c)
	if err != nil {
		return "", err
	}
	// A shared command runs next to a serving Orbit, also on SQLite (without its ownership lock), so it never
	// migrates.
	dbConfig := db.ForData(cfg.Data)
	dbConfig.Access = db.Beside
	if command.exclusive {
		dbConfig.Access = db.Exclusive
	}
	database, err := db.Open(ctx, dbConfig)
	if errors.Is(err, db.ErrOwned) {
		return "", errors.New("Orbit is running on this database: stop it before the repair (also before a --dry-run)")
	}
	if err != nil {
		return "", err
	}
	defer database.Close()
	runner, err := db.Embedded(version)
	if err != nil {
		return "", err
	}
	pending, err := runner.Pending(ctx, database)
	if err != nil {
		return "", err
	}
	if len(pending) > 0 {
		return "", errors.New("the database is not migrated: run `orbit migrate run` first")
	}
	output, err := command.run(ctx, database, args)
	return strings.TrimRight(output, "\n"), err
}

// runImprovementsCommand is `orbit improvements …`; `screenshot` reads the file store (this server's disk or the
// installation's S3 bucket of Admin → Storage).
func runImprovementsCommand(ctx context.Context, database *db.Database, args []string) (string, error) {
	return improvements.RunCommand(ctx, database, args, func(ctx context.Context) (improvements.BlobOpener, error) {
		global, err := parseArgs(globalArgs(os.Args[1:]))
		if err != nil {
			return nil, err
		}
		cfg, err := effectiveConfig(global)
		if err != nil {
			return nil, err
		}
		storage, err := objectstorage.LoadStorage(ctx, database, &cfg.Instance, cfg.AppKey)
		if err != nil {
			return nil, err
		}
		return blobOpener{files.NewTieredBlobStore(files.NewLocalBlobStore(cfg.Data.Attachments), storage, nil)}, nil
	})
}

type blobOpener struct{ store files.BlobStore }

func (b blobOpener) OpenBlob(ctx context.Context, storageKey string) (io.ReadCloser, error) {
	return b.store.Open(ctx, storageKey)
}

// runPagesCommand is `orbit pages repair-markdown [--dry-run]`: turns the GFM tables and Markdown links that the
// agent wrote as plain text into tables and links. Orbit must be stopped (also for a dry run).
func runPagesCommand(ctx context.Context, database *db.Database, args []string) (string, error) {
	if len(args) == 0 || args[0] != "repair-markdown" {
		return "", &improvements.UsageError{Message: "error: 'orbit pages' requires a subcommand: repair-markdown"}
	}
	dryRun := false
	for _, arg := range args[1:] {
		if arg != "--dry-run" {
			return "", &improvements.UsageError{Message: fmt.Sprintf("error: unexpected argument '%s' found", arg)}
		}
		dryRun = true
	}
	report, err := pages.RepairPages(ctx, database, dryRun)
	if err != nil {
		return "", err
	}
	return pages.RepairReport(report, dryRun), nil
}
