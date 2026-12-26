package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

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
                     [--generation-changed] --base-image <image.binpb> --base-catalogue <catalogue.txtpb>
                     --head-image <image.binpb> --head-catalogue <catalogue.txtpb>
                     (the image and catalogue flags are required when --last-tag is given)
  schemacheck go-template --template <buf.gen.go.yaml> --version <vX.Y.Z> --out <dir>
  schemacheck assemble-go --version <vX.Y.Z> --generated <dir> --image <image.binpb>
                     --catalogue <catalogue.txtpb> --sources <release/_go> --out <empty dir>
`

//go:embed go.mod
var toolGoMod []byte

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
		return runCatalogue(args[1:], stderr)
	case "frozen":
		return runFrozen(args[1:], stderr)
	case "release-version":
		return runReleaseVersion(args[1:], stdout, stderr)
	case "go-template":
		return runGoTemplate(args[1:], stdout, stderr)
	case "assemble-go":
		return runAssembleGo(args[1:], stderr)
	case "-h", "-help", "--help", "help":
		_, _ = fmt.Fprint(stdout, usage)
		return exitClean
	default:
		_, _ = fmt.Fprintf(stderr, "unknown subcommand %q\n%s", args[0], usage)
		return exitUsage
	}
}

func runCatalogue(args []string, stderr io.Writer) int {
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
		return report(stderr, problems)
	}

	img, err := check.LoadImage(*imagePath, imageData)
	if err != nil {
		return report(stderr, []check.Problem{{Where: *imagePath, What: err.Error()}})
	}
	return report(stderr, check.CheckCatalogue(
		img,
		check.File{Name: *cataloguePath, Data: catalogueData},
		check.Dir{Name: *protoRoot, FS: os.DirFS(*protoRoot)},
	))
}

func runFrozen(args []string, stderr io.Writer) int {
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
		_, _ = fmt.Fprintf(stderr, "%s does not exist: no release to compare against\n", *baseRoot)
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
		return report(stderr, problems)
	}

	return report(stderr, check.CheckFrozen(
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
	generationChanged := flags.Bool("generation-changed", false, "the generation inputs changed since the last tag")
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
		return report(stderr, problems)
	}

	signals := check.Signals{Breaking: *breaking, GenerationChanged: *generationChanged}
	version, problems := check.NextVersion(*lastTag, versionMajorFile, signals, base, head)
	if len(problems) > 0 {
		return report(stderr, problems)
	}
	if _, err := fmt.Fprintln(stdout, version); err != nil {
		_, _ = fmt.Fprintf(stderr, "writing the version: %v\n", err)
		return exitProblems
	}
	return exitClean
}

func runGoTemplate(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("go-template", flag.ContinueOnError)
	flags.SetOutput(stderr)
	templatePath := flags.String("template", "", "buf generation template for Go")
	version := flags.String("version", "", "release version vX.Y.Z")
	out := flags.String("out", "", "directory the release's generated Go is written to")
	if code, ok := parseFlags(flags, args, "template", "version", "out"); !ok {
		return code
	}

	data, err := os.ReadFile(*templatePath)
	if err != nil {
		return report(stderr, []check.Problem{{Where: *templatePath, What: readError(err)}})
	}
	template, problems := check.GoTemplate(check.File{Name: *templatePath, Data: data}, *version, *out)
	if len(problems) > 0 {
		return report(stderr, problems)
	}
	if _, err := stdout.Write(template); err != nil {
		_, _ = fmt.Fprintf(stderr, "writing the template: %v\n", err)
		return exitProblems
	}
	return exitClean
}

func runAssembleGo(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("assemble-go", flag.ContinueOnError)
	flags.SetOutput(stderr)
	version := flags.String("version", "", "release version vX.Y.Z")
	generated := flags.String("generated", "", "directory buf generated the release's Go into")
	imagePath := flags.String("image", "", "buf image of the whole proto root (binary FileDescriptorSet)")
	cataloguePath := flags.String("catalogue", "", "catalogue textproto")
	sources := flags.String("sources", "", "hand-written Go sources of the release module (release/_go)")
	out := flags.String("out", "", "empty or absent directory the release module is written to")
	if code, ok := parseFlags(flags, args, "version", "generated", "image", "catalogue", "sources", "out"); !ok {
		return code
	}

	var problems []check.Problem
	read := func(name string) []byte {
		data, err := os.ReadFile(name)
		if err != nil {
			problems = append(problems, check.Problem{Where: name, What: readError(err)})
		}
		return data
	}
	imageData := read(*imagePath)
	catalogueData := read(*cataloguePath)
	for _, dir := range []string{*generated, *sources} {
		if what := dirError(dir); what != "" {
			problems = append(problems, check.Problem{Where: dir, What: what})
		}
	}
	if what := emptyOutError(*out); what != "" {
		problems = append(problems, check.Problem{Where: *out, What: what})
	}
	if len(problems) > 0 {
		return report(stderr, problems)
	}

	files, problems := check.AssembleGoModule(check.GoModuleInputs{
		Version:   *version,
		Generated: check.Dir{Name: *generated, FS: os.DirFS(*generated)},
		Sources:   check.Dir{Name: *sources, FS: os.DirFS(*sources)},
		Image:     check.File{Name: *imagePath, Data: imageData},
		Catalogue: check.File{Name: *cataloguePath, Data: catalogueData},
		ToolGoMod: check.File{Name: "go.mod of schemacheck", Data: toolGoMod},
	})
	if len(problems) > 0 {
		return report(stderr, problems)
	}
	if err := writeModule(*out, files); err != nil {
		return report(stderr, []check.Problem{{Where: *out, What: err.Error()}})
	}
	return exitClean
}

func emptyOutError(name string) string {
	entries, err := os.ReadDir(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ""
	case err != nil:
		if what := dirError(name); what != "" {
			return what
		}
		return readError(err)
	case len(entries) > 0:
		return "is not empty"
	default:
		return ""
	}
}

func writeModule(dir string, files []check.File) error {
	for _, f := range files {
		target := filepath.Join(dir, filepath.FromSlash(f.Name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("creating the directory of %s: %w", f.Name, err)
		}
		if err := os.WriteFile(target, f.Data, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", f.Name, err)
		}
	}
	return nil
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

func report(stderr io.Writer, problems []check.Problem) int {
	for _, p := range problems {
		_, _ = fmt.Fprintln(stderr, p.String())
	}
	if len(problems) > 0 {
		return exitProblems
	}
	return exitClean
}
