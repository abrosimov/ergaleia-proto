package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

const (
	exitClean    = 0
	exitProblems = 1
	exitUsage    = 2
)

const usage = `usage:
  schemacheck catalogue --image <image.binpb> --catalogue <catalogue.txtpb> --proto-root <proto>
  schemacheck frozen --base <proto root of the last release> --base-catalogue <its catalogue.txtpb>
                     --head <proto root now> --head-catalogue <catalogue.txtpb> [--allow-removal]
  schemacheck release-version --version-major <VERSION_MAJOR> [--last-tag <vX.Y.Z>] [--breaking]
                     --base-image <image.binpb> --base-catalogue <catalogue.txtpb>
                     --head-image <image.binpb> --head-catalogue <catalogue.txtpb>
                     (the image and catalogue flags are required when --last-tag is given)
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "catalogue":
		return runCatalogue(args[1:], stdout, stderr)
	case "frozen":
		return runFrozen(args[1:], stdout, stderr)
	case "release-version":
		return runReleaseVersion(args[1:], stdout, stderr)
	case "-h", "-help", "--help", "help":
		_, _ = fmt.Fprint(stdout, usage)
		return exitClean
	default:
		_, _ = fmt.Fprintf(stderr, "unknown subcommand %q\n%s", args[0], usage)
		return exitUsage
	}
}

func runCatalogue(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("catalogue", flag.ContinueOnError)
	flags.SetOutput(stderr)
	imagePath := flags.String("image", "", "buf image of the proto root (binary FileDescriptorSet)")
	cataloguePath := flags.String("catalogue", "", "catalogue textproto")
	protoRoot := flags.String("proto-root", "", "proto root the image was built from")
	if code, ok := parseFlags(flags, args, "image", "catalogue", "proto-root"); !ok {
		return code
	}

	var problems []check.Problem
	imageData, err := os.ReadFile(*imagePath)
	if err != nil {
		problems = append(problems, check.Problem{Where: *imagePath, What: readError(err)})
	}
	catalogueData, err := os.ReadFile(*cataloguePath)
	if err != nil {
		problems = append(problems, check.Problem{Where: *cataloguePath, What: readError(err)})
	}
	if what := dirError(*protoRoot); what != "" {
		problems = append(problems, check.Problem{Where: *protoRoot, What: what})
	}
	if len(problems) > 0 {
		return report(stdout, problems)
	}

	img, err := check.LoadImage(*imagePath, imageData)
	if err != nil {
		return report(stdout, []check.Problem{{Where: *imagePath, What: err.Error()}})
	}
	return report(stdout, check.CheckCatalogue(
		img,
		check.File{Name: *cataloguePath, Data: catalogueData},
		check.Dir{Name: *protoRoot, FS: os.DirFS(*protoRoot)},
	))
}

func runFrozen(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("frozen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	baseRoot := flags.String("base", "", "proto root of the last release; absent when nothing has been released")
	baseCatalogue := flags.String("base-catalogue", "", "catalogue textproto of the last release")
	headRoot := flags.String("head", "", "proto root now")
	headCatalogue := flags.String("head-catalogue", "", "catalogue textproto now")
	allowRemoval := flags.Bool("allow-removal", false, "allow removing released revisions and catalogue entries (major release)")
	if code, ok := parseFlags(flags, args, "base", "base-catalogue", "head", "head-catalogue"); !ok {
		return code
	}

	if _, err := os.Stat(*baseRoot); errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintf(stdout, "%s does not exist: no release to compare against\n", *baseRoot)
		return exitClean
	}

	var problems []check.Problem
	if what := dirError(*baseRoot); what != "" {
		problems = append(problems, check.Problem{Where: *baseRoot, What: what})
	}
	if what := dirError(*headRoot); what != "" {
		problems = append(problems, check.Problem{Where: *headRoot, What: what})
	}
	baseData, err := os.ReadFile(*baseCatalogue)
	if err != nil {
		problems = append(problems, check.Problem{Where: *baseCatalogue, What: readError(err)})
	}
	headData, err := os.ReadFile(*headCatalogue)
	if err != nil {
		problems = append(problems, check.Problem{Where: *headCatalogue, What: readError(err)})
	}
	if len(problems) > 0 {
		return report(stdout, problems)
	}

	return report(stdout, check.CheckFrozen(
		check.Release{
			Root:      check.Dir{Name: *baseRoot, FS: os.DirFS(*baseRoot)},
			Catalogue: check.File{Name: *baseCatalogue, Data: baseData},
		},
		check.Release{
			Root:      check.Dir{Name: *headRoot, FS: os.DirFS(*headRoot)},
			Catalogue: check.File{Name: *headCatalogue, Data: headData},
		},
		*allowRemoval,
	))
}

func runReleaseVersion(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("release-version", flag.ContinueOnError)
	flags.SetOutput(stderr)
	lastTag := flags.String("last-tag", "", "tag of the last release; empty when nothing has been released")
	versionMajor := flags.String("version-major", "", "the VERSION_MAJOR file")
	breaking := flags.Bool("breaking", false, "buf breaking of HEAD against the last tag failed")
	baseImage := flags.String("base-image", "", "buf image of the last tag's proto root, with source info")
	baseCatalogue := flags.String("base-catalogue", "", "catalogue textproto of the last tag")
	headImage := flags.String("head-image", "", "buf image of HEAD's proto root, with source info")
	headCatalogue := flags.String("head-catalogue", "", "catalogue textproto of HEAD")
	if code, ok := parseFlags(flags, args, "version-major"); !ok {
		return code
	}
	if *lastTag != "" {
		if code, ok := requireFlags(flags, "base-image", "base-catalogue", "head-image", "head-catalogue"); !ok {
			return code
		}
	}

	var problems []check.Problem
	read := func(name string) []byte {
		data, err := os.ReadFile(name)
		if err != nil {
			problems = append(problems, check.Problem{Where: name, What: readError(err)})
		}
		return data
	}
	versionMajorFile := check.File{Name: *versionMajor, Data: read(*versionMajor)}
	var base, head check.Snapshot
	if *lastTag != "" {
		base = check.Snapshot{
			Image:     check.File{Name: *baseImage, Data: read(*baseImage)},
			Catalogue: check.File{Name: *baseCatalogue, Data: read(*baseCatalogue)},
		}
		head = check.Snapshot{
			Image:     check.File{Name: *headImage, Data: read(*headImage)},
			Catalogue: check.File{Name: *headCatalogue, Data: read(*headCatalogue)},
		}
	}
	if len(problems) > 0 {
		return report(stdout, problems)
	}

	version, problems := check.NextVersion(*lastTag, versionMajorFile, *breaking, base, head)
	if len(problems) > 0 {
		return report(stdout, problems)
	}
	if _, err := fmt.Fprintln(stdout, version); err != nil {
		_, _ = fmt.Fprintf(stderr, "writing the version: %v\n", err)
		return exitProblems
	}
	return exitClean
}

func parseFlags(flags *flag.FlagSet, args []string, required ...string) (int, bool) {
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitClean, false
		}
		return exitUsage, false
	}
	if flags.NArg() > 0 {
		_, _ = fmt.Fprintf(flags.Output(), "%s: unexpected argument %q\n%s", flags.Name(), flags.Arg(0), usage)
		return exitUsage, false
	}
	return requireFlags(flags, required...)
}

func requireFlags(flags *flag.FlagSet, required ...string) (int, bool) {
	var missing bool
	for _, name := range required {
		if flags.Lookup(name).Value.String() == "" {
			_, _ = fmt.Fprintf(flags.Output(), "%s: flag --%s is required\n", flags.Name(), name)
			missing = true
		}
	}
	if missing {
		_, _ = fmt.Fprint(flags.Output(), usage)
		return exitUsage, false
	}
	return 0, true
}

func readError(err error) string {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return "cannot read: " + pathErr.Err.Error()
	}
	return "cannot read: " + err.Error()
}

func dirError(name string) string {
	info, err := os.Stat(name)
	if err != nil {
		return readError(err)
	}
	if !info.IsDir() {
		return "is not a directory"
	}
	return ""
}

func report(stdout io.Writer, problems []check.Problem) int {
	for _, p := range problems {
		_, _ = fmt.Fprintln(stdout, p.String())
	}
	if len(problems) > 0 {
		return exitProblems
	}
	return exitClean
}
