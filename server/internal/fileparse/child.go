package fileparse

// child.go: parsing and patching in a child process of this program (`orbit parse-file`, `orbit patch-xlsx`)
// without an environment, with memory and CPU limits, and with a time limit that kills it. A crash ends only that
// one read (file_parse.rs run_child, parse_in_child; file_content.rs FileReader).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"runtime/debug"
	"strconv"
	"strings"
)

const (
	childMemoryBytes = 1536 * 1024 * 1024
	childCPUSeconds  = 30
)

// childAnswer is the JSON the parse child writes: the part, or the error.
type childAnswer struct {
	Parsed *Parsed     `json:"parsed,omitempty"`
	Error  *ParseError `json:"error,omitempty"`
}

// RunChild is `orbit parse-file`: bytes on stdin, the answer as JSON on stdout. args are the arguments after the
// command name.
func RunChild(args []string) error {
	limitThisProcess()
	debug.SetMemoryLimit(childMemoryBytes / 2)
	flags := flag.NewFlagSet("parse-file", flag.ContinueOnError)
	kind := flags.String("kind", "", "")
	tabSeparated := flags.Bool("tab-separated", false, "")
	sheet := flags.String("sheet", "", "")
	offset := flags.Uint64("offset", 0, "")
	limit := flags.Uint64("limit", 0, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	request := Request{TabSeparated: *tabSeparated, Offset: *offset, Limit: *limit}
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "sheet" {
			request.Sheet = sheet
		}
	})
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	stdout := os.Stdout
	var answer childAnswer
	parsed, err := parseSafely(Kind(strings.ReplaceAll(*kind, "-", "_")), data, request)
	if err != nil {
		parseErr := ErrUnreadable
		errors.As(err, &parseErr)
		answer.Error = &parseErr
	} else {
		answer.Parsed = &parsed
	}
	return json.NewEncoder(stdout).Encode(answer)
}

// parseSafely is Parse; a panic of a parser is an unreadable file.
func parseSafely(kind Kind, data []byte, request Request) (parsed Parsed, err error) {
	defer func() {
		if recover() != nil {
			parsed, err = Parsed{}, ErrUnreadable
		}
	}()
	return Parse(kind, data, request)
}

// RunPatchChild is `orbit patch-xlsx`: a JSON line with the request, then the workbook on stdin. The answer starts
// with O and the new file, or E and the error as JSON.
func RunPatchChild() error {
	limitThisProcess()
	debug.SetMemoryLimit(childMemoryBytes / 2)
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	result, patchErr := patchInput(input)
	if patchErr != nil {
		os.Stdout.Write([]byte("E"))
		return json.NewEncoder(os.Stdout).Encode(patchErr)
	}
	os.Stdout.Write([]byte("O"))
	_, err = os.Stdout.Write(result)
	return err
}

func patchInput(input []byte) (file []byte, patchErr *PatchError) {
	defer func() {
		if recover() != nil {
			file, patchErr = nil, unreadable()
		}
	}()
	end := bytes.IndexByte(input, '\n')
	if end < 0 {
		return nil, unreadable()
	}
	var request PatchRequest
	if json.Unmarshal(input[:end], &request) != nil {
		return nil, unreadable()
	}
	file, err := Patch(input[end+1:], request)
	if err != nil {
		var known *PatchError
		if errors.As(err, &known) {
			return nil, known
		}
		return nil, unreadable()
	}
	return file, nil
}

// Program runs the children: this program, or (tests) an in-process stand-in.
type Program struct {
	// Path is the program; "" parses in this process (tests).
	Path string
}

// ThisProgram is the running binary as the parser.
func ThisProgram() Program {
	path, err := os.Executable()
	if err != nil {
		slog.Warn("the file parser cannot find its program", "error", err)
		return Program{Path: "/nonexistent"}
	}
	return Program{Path: path}
}

// run runs the child with input on stdin, and returns what it wrote. Any failure of the child (killed at a limit,
// out of memory, a crash) is ErrLimit after the time limit and otherwise ErrUnreadable.
func (p Program) run(ctx context.Context, args []string, input []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, parseTime)
	defer cancel()
	command := exec.CommandContext(ctx, p.Path, args...)
	command.Env = []string{}
	command.Stdin = bytes.NewReader(input)
	var output limitedBuffer
	command.Stdout = &output
	command.Stderr = nil
	err := command.Run()
	if ctx.Err() != nil {
		return nil, ErrLimit
	}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			slog.Warn("start file parser", "error", err)
		}
		return nil, ErrUnreadable
	}
	return output.Bytes(), nil
}

// limitedBuffer keeps at most maxOutputBytes.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if left := maxOutputBytes - b.Len(); left < len(p) {
		b.Buffer.Write(p[:max(left, 0)])
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

// Parse parses in a child process.
func (p Program) Parse(ctx context.Context, kind Kind, data []byte, request Request) (Parsed, error) {
	if p.Path == "" {
		return parseSafely(kind, data, request)
	}
	args := []string{"parse-file", "--kind", strings.ReplaceAll(string(kind), "_", "-"), "--offset",
		strconv.FormatUint(request.Offset, 10), "--limit", strconv.FormatUint(request.Limit, 10)}
	if request.TabSeparated {
		args = append(args, "--tab-separated")
	}
	if request.Sheet != nil {
		args = append(args, "--sheet="+*request.Sheet)
	}
	output, err := p.run(ctx, args, data)
	if err != nil {
		return Parsed{}, err
	}
	var answer childAnswer
	if json.Unmarshal(output, &answer) != nil {
		return Parsed{}, ErrUnreadable
	}
	if answer.Error != nil {
		return Parsed{}, *answer.Error
	}
	if answer.Parsed == nil {
		return Parsed{}, ErrUnreadable
	}
	return *answer.Parsed, nil
}

// Patch changes cells of a workbook in a child process.
func (p Program) Patch(ctx context.Context, data []byte, request PatchRequest) ([]byte, error) {
	line, err := json.Marshal(request)
	if err != nil {
		return nil, unreadable()
	}
	input := append(append(line, '\n'), data...)
	if p.Path == "" {
		file, patchErr := patchInput(input)
		if patchErr != nil {
			return nil, patchErr
		}
		return file, nil
	}
	output, err := p.run(ctx, []string{"patch-xlsx"}, input)
	if err != nil {
		return nil, fromParse(err)
	}
	switch {
	case len(output) > 0 && output[0] == 'O':
		return output[1:], nil
	case len(output) > 0 && output[0] == 'E':
		var known PatchError
		if json.Unmarshal(output[1:], &known) != nil || known.Kind == "" {
			return nil, unreadable()
		}
		return nil, &known
	}
	return nil, unreadable()
}
