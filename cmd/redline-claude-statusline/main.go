// Command redline-claude-statusline consumes one Claude Code status event on
// stdin, saves the two allowance windows and prints a compact status line.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/croutoncreations/redline/internal/nativeusage"
)

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, in io.Reader, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("redline-claude-statusline", flag.ContinueOnError)
	fs.SetOutput(errOut)
	file := fs.String("file", "", "absolute path to a private snapshot file for this profile")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *file == "" || fs.NArg() != 0 {
		fs.Usage()
		return 2
	}
	line, err := (nativeusage.ClaudeStatusLine{}).Record(in, *file)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	fmt.Fprintln(out, line)
	return 0
}
