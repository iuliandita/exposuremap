package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/iuliandita/exposuremap/internal/report"
)

const usage = `usage:
  exposuremap diff --base PATH --head PATH [--base-root PATH] [--head-root PATH]
    [--base-override PATH ...] [--head-override PATH ...]
    [--context PATH] [--format json|markdown|sarif|mermaid]
  exposuremap benchmark <validate|mine|materialize|mutate|run|score>
  exposuremap version
`

// flagError returns the exit code for arguments that flag.Parse did not accept.
// The package has then written the help or the error already.
func flagError(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}

// Run executes the command and returns its process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	return RunWithDependencies(args, stdout, stderr, defaultDependencies())
}

// RunWithDependencies executes the command with explicit external dependencies.
func RunWithDependencies(args []string, stdout, stderr io.Writer, dependencies Dependencies) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintln(stdout, "exposuremap "+report.AnalyzerVersion)
		return 0
	}
	if args[0] == "benchmark" {
		return runBenchmark(args[1:], stdout, stderr, normalizeDependencies(dependencies))
	}
	if args[0] == "diff" {
		return runDiff(args[1:], stdout, stderr)
	}

	fmt.Fprintf(stderr, "unknown command %q\n", args[0])
	return 2
}
