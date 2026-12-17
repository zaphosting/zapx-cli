package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"
)

// printJSON writes v as indented JSON.
func (a *app) printJSON(v any) error {
	enc := json.NewEncoder(a.out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// render prints v as JSON with -o json, otherwise calls table.
func (a *app) render(v any, table func(t *tabwriter.Writer)) error {
	js, err := a.jsonOutput()
	if err != nil {
		return err
	}
	if js {
		return a.printJSON(v)
	}
	tw := tabwriter.NewWriter(a.out, 0, 0, 2, ' ', 0)
	table(tw)
	return tw.Flush()
}

func row(t *tabwriter.Writer, cols ...any) {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = cell(c)
	}
	fmt.Fprintln(t, strings.Join(parts, "\t"))
}

func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return "-"
	case *string:
		if x == nil || *x == "" {
			return "-"
		}
		return *x
	case string:
		if x == "" {
			return "-"
		}
		return x
	case *int:
		if x == nil {
			return "-"
		}
		return fmt.Sprint(*x)
	case *bool:
		if x == nil {
			return "-"
		}
		return yesNo(*x)
	case bool:
		return yesNo(x)
	}
	return fmt.Sprint(v)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func money(cents int64, currency string) string {
	return fmt.Sprintf("%d.%02d %s", cents/100, abs(cents%100), strings.ToUpper(currency))
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// info prints progress to stderr unless JSON output is requested.
func (a *app) info(format string, args ...any) {
	if js, _ := a.jsonOutput(); js {
		return
	}
	fmt.Fprintf(a.errOut, format+"\n", args...)
}

// confirm asks a yes/no question unless --yes is set. Without a terminal it
// refuses, so scripts must pass --yes explicitly.
func (a *app) confirm(question string) error {
	if a.yes {
		return nil
	}
	f, ok := a.in.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return errors.New("confirmation required: re-run with --yes")
	}
	fmt.Fprintf(a.errOut, "%s [y/N]: ", question)
	line, _ := bufio.NewReader(a.in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errors.New("aborted")
}
