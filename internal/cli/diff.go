package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iuliandita/exposuremap/internal/analyze"
	composeparser "github.com/iuliandita/exposuremap/internal/compose"
	"github.com/iuliandita/exposuremap/internal/graph"
	"github.com/iuliandita/exposuremap/internal/projectconfig"
	"github.com/iuliandita/exposuremap/internal/report"
)

const parseTimeout = 5 * time.Second

type stringListFlag []string

func (values *stringListFlag) String() string {
	return strings.Join(*values, ",")
}

func (values *stringListFlag) Set(value string) error {
	*values = append(*values, value)
	return nil
}

func runDiff(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("diff", flag.ContinueOnError)
	flags.SetOutput(stderr)
	basePath := flags.String("base", "", "path to the base Compose file")
	headPath := flags.String("head", "", "path to the head Compose file")
	baseRoot := flags.String("base-root", "", "root containing base Compose imports")
	headRoot := flags.String("head-root", "", "root containing head Compose imports")
	var baseOverrides stringListFlag
	var headOverrides stringListFlag
	flags.Var(&baseOverrides, "base-override", "ordered base Compose override path (repeatable)")
	flags.Var(&headOverrides, "head-override", "ordered head Compose override path (repeatable)")
	contextPath := flags.String("context", "", "path to an explicit ExposureMap context file")
	format := flags.String("format", "json", "report format: json, markdown, sarif, or mermaid")
	if err := flags.Parse(args); err != nil {
		return flagError(err)
	}
	if flags.NArg() != 0 {
		fmt.Fprintf(stderr, "diff does not take the argument %q\n", flags.Arg(0))
		return 2
	}
	if *basePath == "" || *headPath == "" {
		fmt.Fprintln(stderr, "diff requires --base PATH --head PATH [project options] [--context PATH] [--format json|markdown|sarif|mermaid]")
		return 2
	}
	if !slices.Contains([]string{"json", "markdown", "sarif", "mermaid"}, *format) {
		fmt.Fprintln(stderr, "--format must be json, markdown, sarif, or mermaid")
		return 2
	}
	var sarifNames map[string]string
	if *format == "sarif" {
		located, ok := sarifPaths(*headPath, headOverrides)
		if !ok {
			fmt.Fprintln(stderr, "--format sarif requires head files inside the working directory")
			return 2
		}
		sarifNames = located
	}
	variables := projectconfig.Variables{}
	if *contextPath != "" {
		loaded, err := projectconfig.Load(*contextPath)
		if err != nil {
			fmt.Fprintf(stderr, "load context: %v\n", err)
			return 2
		}
		variables = loaded
	}

	base, baseError := parseRevision(composeparser.ProjectInput{
		Primary:   *basePath,
		Root:      *baseRoot,
		Overrides: append([]string(nil), baseOverrides...),
		Variables: variables.Base,
	})
	head, headError := parseRevision(composeparser.ProjectInput{
		Primary:   *headPath,
		Root:      *headRoot,
		Overrides: append([]string(nil), headOverrides...),
		Variables: variables.Head,
	})
	var result report.Report
	if baseError != nil || headError != nil {
		diagnostics := make([]string, 0, 2)
		if baseError != nil {
			diagnostics = append(diagnostics, "base: "+baseError.Error())
		}
		if headError != nil {
			diagnostics = append(diagnostics, "head: "+headError.Error())
		}
		result = report.Incomplete(diagnostics...)
	} else {
		analysis := analyze.Compare(base, head)
		result = report.Complete(analysis.Changes, analysis.Findings)
		result.Diagnostics = analysis.Diagnostics
	}

	var err error
	switch *format {
	case "markdown":
		err = report.RenderMarkdown(stdout, result)
	case "sarif":
		locations := report.Locations{Default: report.Location{Path: sarifNames[*headPath], Line: 1}}
		// The parser has checked the number and size of the files by then.
		if headError == nil {
			locations.Services = serviceLocations(sarifNames, *headPath, headOverrides)
		}
		err = report.RenderSARIF(stdout, result, locations)
	case "mermaid":
		err = report.RenderMermaid(stdout, result)
	default:
		err = report.RenderJSON(stdout, result)
	}
	if err != nil {
		fmt.Fprintf(stderr, "write report: %v\n", err)
		return 2
	}
	return 0
}

// sarifPaths returns the head files relative to the working directory, which
// must be the repository root for a code host to place them.
func sarifPaths(primary string, overrides []string) (map[string]string, bool) {
	paths := append([]string{primary}, overrides...)
	relative := make(map[string]string, len(paths))
	for _, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, false
		}
		working, err := filepath.Abs(".")
		if err != nil {
			return nil, false
		}
		name, err := filepath.Rel(working, absolute)
		if err != nil || !filepath.IsLocal(name) {
			return nil, false
		}
		relative[path] = filepath.ToSlash(name)
	}
	return relative, true
}

func serviceLocations(names map[string]string, primary string, overrides []string) map[string]report.Location {
	result := make(map[string]report.Location)
	for service, location := range composeparser.LocateServices(append([]string{primary}, overrides...)...) {
		result[service] = report.Location{Path: names[location.Path], Line: location.Line}
	}
	return result
}

func parseRevision(input composeparser.ProjectInput) (graph.Revision, error) {
	ctx, cancel := context.WithTimeout(context.Background(), parseTimeout)
	defer cancel()
	return composeparser.ParseProject(ctx, input)
}
