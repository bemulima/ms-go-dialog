package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
)

var identifier = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

type operation struct {
	method, path, summary string
	// For methods with a JSON body, keyField identifies an owner request UUID
	// which must also be sent in the Idempotency-Key header. "-" means a separate flag.
	keyField    string
	defaultBody string
	prepare     func(json.RawMessage) (json.RawMessage, error)
	project     func(json.RawMessage) (json.RawMessage, error)
}

func Run(ctx context.Context, args []string, in io.Reader, out, diagnostic io.Writer) int {
	if len(args) == 0 || (len(args) == 1 && args[0] == "--help") {
		names := make([]string, 0, len(operations))
		for name := range operations {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if _, err := fmt.Fprintf(out, "%s  %s\n", name, operations[name].summary); err != nil {
				return 1
			}
		}
		return 0
	}
	if len(args) < 2 {
		_, _ = fmt.Fprintln(diagnostic, "expected group and action")
		return 2
	}
	name := args[0] + " " + args[1]
	op, ok := operations[name]
	if !ok {
		_, _ = fmt.Fprintln(diagnostic, "unknown command; see --help")
		return 2
	}
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Parse errors may contain raw caller input.
	format := flags.String("format", "json", "output format (json)")
	var id, input, key string
	if strings.Contains(op.path, "{id}") {
		flags.StringVar(&id, "id", "", "owner resource UUID (required)")
	}
	if op.method != "GET" {
		flags.StringVar(&input, "input", "", "owner JSON request file, or - for stdin")
	}
	if op.keyField == "-" {
		flags.StringVar(&key, "key", "", "owner idempotency UUID (required)")
	}
	if err := flags.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			if _, err := fmt.Fprintln(out, name, "—", op.summary); err != nil {
				return 1
			}
			flags.SetOutput(out)
			flags.PrintDefaults()
			return 0
		}
		_, _ = fmt.Fprintln(diagnostic, "invalid command flags; see --help")
		return 2
	}
	if flags.NArg() != 0 || *format != "json" {
		_, _ = fmt.Fprintln(diagnostic, "invalid arguments or format")
		return 2
	}
	path := op.path
	if strings.Contains(path, "{id}") {
		if !identifier.MatchString(id) {
			_, _ = fmt.Fprintln(diagnostic, "expected a canonical resource UUID")
			return 2
		}
		path = strings.Replace(path, "{id}", id, 1)
	}
	var body json.RawMessage
	if op.method != "GET" {
		body = json.RawMessage(op.defaultBody)
		if input != "" {
			if input != "-" {
				file, err := os.Open(input)
				if err != nil {
					_, _ = fmt.Fprintln(diagnostic, "cannot open input file")
					return 2
				}
				defer func() { _ = file.Close() }()
				in = file
			}
			const limit = 1 << 20
			b, err := io.ReadAll(io.LimitReader(in, limit+1))
			if err != nil || len(b) > limit {
				_, _ = fmt.Fprintln(diagnostic, "input exceeds limit or cannot be read")
				return 2
			}
			body = bytes.TrimSpace(b)
		}
		if len(body) == 0 || body[0] != '{' || !json.Valid(body) {
			_, _ = fmt.Fprintln(diagnostic, "expected one owner JSON object via --input")
			return 2
		}
		if op.prepare != nil {
			var err error
			body, err = op.prepare(body)
			if err != nil {
				_, _ = fmt.Fprintln(diagnostic, "invalid owner request")
				return 2
			}
		}
	}
	if op.keyField != "" {
		if op.keyField != "-" {
			var fields map[string]json.RawMessage
			if json.Unmarshal(body, &fields) != nil || json.Unmarshal(fields[op.keyField], &key) != nil {
				_, _ = fmt.Fprintln(diagnostic, "missing request identity:", op.keyField)
				return 2
			}
		}
		if !identifier.MatchString(key) {
			_, _ = fmt.Fprintln(diagnostic, "expected a canonical request UUID")
			return 2
		}
	}
	var keys []string
	if key != "" {
		keys = []string{key}
	}
	result, err := OwnerRequest(ctx, op.method, path, body, true, keys...)
	if err != nil {
		_, _ = fmt.Fprintln(diagnostic, err)
		return ownerExitCode(ctx, err)
	}
	if op.project != nil {
		result, err = op.project(result)
		if err != nil {
			_, _ = fmt.Fprintln(diagnostic, "invalid owner response")
			return 1
		}
	}
	if !json.Valid(result) {
		_, _ = fmt.Fprintln(diagnostic, "owner response is not JSON")
		return 1
	}
	if err := json.NewEncoder(out).Encode(result); err != nil {
		_, _ = fmt.Fprintln(diagnostic, "cannot write result")
		return 1
	}
	return 0
}
