package main

// Fork (S5b drive): the internal commands of the file parser's child process (`orbit parse-file`, `orbit
// patch-xlsx`, file_parse.rs). The server starts them with exactly these names first and an empty environment, so
// they run before any option or configuration is read. `orbit drive` (the wellrox import) is in forkCommands.

import (
	"fmt"
	"os"

	"github.com/coollabsio/orbit/server/internal/fileparse"
)

func init() {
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
