package check_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/abrosimov/ergaleia-proto/tools/schemacheck/internal/check"
)

const (
	baseCatalogueName = "base-catalogue.txtpb"
	headCatalogueName = "head-catalogue.txtpb"
)

func releasedFiles() map[string]string {
	return map[string]string{
		revisionDir + "/a.proto":     "syntax = \"proto3\";\n",
		revisionDir + "/sub/b.proto": "message B {}\n",
	}
}

func edited(files map[string]string, edit func(map[string]string)) map[string]string {
	c := maps.Clone(files)
	edit(c)
	return c
}

func baseRelease(catalogue string, files map[string]string) check.Release {
	return check.Release{
		Root:      check.Dir{Name: "base", FS: tree(files)},
		Catalogue: check.File{Name: baseCatalogueName, Data: []byte(catalogue)},
	}
}

func headRelease(catalogue string, files map[string]string) check.Release {
	return check.Release{
		Root:      check.Dir{Name: "head", FS: tree(files)},
		Catalogue: check.File{Name: headCatalogueName, Data: []byte(catalogue)},
	}
}

func TestCheckFrozenIdenticalTreesAreClean(t *testing.T) {
	cat := catalogueText(validEntry())
	for _, allow := range []bool{false, true} {
		requireNoProblems(t, check.CheckFrozen(baseRelease(cat, releasedFiles()), headRelease(cat, releasedFiles()), allow))
	}
}

func TestCheckFrozenFiles(t *testing.T) {
	cat := catalogueText(validEntry())
	tests := []struct {
		name  string
		head  map[string]string
		allow bool
		want  []string
	}{
		{
			name: "a changed byte",
			head: edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "syntax = \"proto3\";\n " }),
			want: []string{"head/" + revisionDir + "/a.proto: file of released revision " + revisionDir + " was changed"},
		},
		{
			name:  "a changed byte with removal allowed",
			head:  edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "other" }),
			allow: true,
			want:  []string{"was changed"},
		},
		{
			name: "a changed file in a subdirectory",
			head: edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/sub/b.proto"] = "message B {} " }),
			want: []string{"head/" + revisionDir + "/sub/b.proto: file of released revision"},
		},
		{
			name: "a file added under the released revision",
			head: edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/c.proto"] = "x" }),
			want: []string{"head/" + revisionDir + "/c.proto: file added to released revision " + revisionDir},
		},
		{
			name: "a file added in a new subdirectory of the released revision",
			head: edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/new/c.proto"] = "x" }),
			want: []string{"file added to released revision"},
		},
		{
			name: "a file added under a revision no entry references",
			head: edited(releasedFiles(), func(m map[string]string) { m["ergaleia/third_party/antigravity/v1_7_0/a.proto"] = "x" }),
		},
		{
			name: "a file added outside the vendor tree",
			head: edited(releasedFiles(), func(m map[string]string) { m["ergaleia/transcript/v1/transcript.proto"] = "x" }),
		},
		{
			name: "a released file removed while its directory stays",
			head: edited(releasedFiles(), func(m map[string]string) { delete(m, revisionDir+"/sub/b.proto") }),
			want: []string{"head/" + revisionDir + "/sub/b.proto: file of released revision " + revisionDir + " was removed"},
		},
		{
			name:  "a released file removed while its directory stays, with removal allowed",
			head:  edited(releasedFiles(), func(m map[string]string) { delete(m, revisionDir+"/sub/b.proto") }),
			allow: true,
			want:  []string{"was removed"},
		},
		{
			name: "a released file replaced by another name with the same content",
			head: map[string]string{
				revisionDir + "/a.proto":     "syntax = \"proto3\";\n",
				revisionDir + "/sub/c.proto": "message B {}\n",
			},
			want: []string{"sub/b.proto: file of released revision " + revisionDir + " was removed", "sub/c.proto: file added to released revision"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := check.CheckFrozen(baseRelease(cat, releasedFiles()), headRelease(cat, tt.head), tt.allow)
			requireProblems(t, problems, tt.want...)
		})
	}
}

func TestCheckFrozenRemovedRevisionDirectory(t *testing.T) {
	cat := catalogueText(validEntry())
	other := validEntry()
	other.appVersion = "2.0.0"
	other.revision = "v2_0_0"
	both := catalogueText(validEntry(), other)
	otherDir := "ergaleia/third_party/antigravity/v2_0_0"
	baseFiles := edited(releasedFiles(), func(m map[string]string) { m[otherDir+"/a.proto"] = "y" })

	t.Run("the directory removed without allow-removal", func(t *testing.T) {
		problems := check.CheckFrozen(
			baseRelease(both, baseFiles),
			headRelease(cat, releasedFiles()),
			false,
		)
		requireProblems(t, problems,
			"released entry is missing from head-catalogue.txtpb; removal needs a major release (--allow-removal)",
			"head/"+otherDir+": released revision directory was removed; removal needs a major release (--allow-removal)",
		)
	})

	t.Run("the directory removed with allow-removal", func(t *testing.T) {
		problems := check.CheckFrozen(
			baseRelease(both, baseFiles),
			headRelease(cat, releasedFiles()),
			true,
		)
		requireNoProblems(t, problems)
	})

	t.Run("the directory removed while the entry stays", func(t *testing.T) {
		problems := check.CheckFrozen(
			baseRelease(both, baseFiles),
			headRelease(both, releasedFiles()),
			true,
		)
		requireNoProblems(t, problems)
	})

	t.Run("the directory replaced by a file is a problem even with allow-removal", func(t *testing.T) {
		head := edited(releasedFiles(), func(m map[string]string) { m[otherDir] = "not a directory" })
		problems := check.CheckFrozen(
			baseRelease(both, baseFiles),
			headRelease(cat, head),
			true,
		)
		requireProblems(t, problems, "head/"+otherDir+": ")
	})

	t.Run("every released directory removed", func(t *testing.T) {
		problems := check.CheckFrozen(
			baseRelease(both, baseFiles),
			headRelease("", map[string]string{"README": "x"}),
			false,
		)
		requireProblems(t, problems,
			`entry 1 (vendor "antigravity", app_version "1.6.4")`,
			`entry 2 (vendor "antigravity", app_version "2.0.0")`,
			"head/"+revisionDir+": released revision directory was removed",
			"head/"+otherDir+": released revision directory was removed",
		)
	})
}

func TestCheckFrozenRemovedEntry(t *testing.T) {
	other := validEntry()
	other.appVersion = "1.6.5"
	both := catalogueText(validEntry(), other)
	only := catalogueText(validEntry())

	t.Run("without allow-removal", func(t *testing.T) {
		problems := check.CheckFrozen(baseRelease(both, releasedFiles()), headRelease(only, releasedFiles()), false)
		requireProblems(t, problems, `base-catalogue.txtpb: entry 2 (vendor "antigravity", app_version "1.6.5"): released entry is missing from head-catalogue.txtpb`)
	})

	t.Run("with allow-removal", func(t *testing.T) {
		problems := check.CheckFrozen(baseRelease(both, releasedFiles()), headRelease(only, releasedFiles()), true)
		requireNoProblems(t, problems)
	})

	t.Run("an entry whose app_version was edited counts as removed", func(t *testing.T) {
		renamed := validEntry()
		renamed.appVersion = "1.6.40"
		problems := check.CheckFrozen(baseRelease(only, releasedFiles()), headRelease(catalogueText(renamed), releasedFiles()), false)
		requireProblems(t, problems, "released entry is missing")
	})

	t.Run("an entry whose vendor was edited counts as removed", func(t *testing.T) {
		renamed := validEntry()
		renamed.vendor = "other"
		problems := check.CheckFrozen(baseRelease(only, releasedFiles()), headRelease(catalogueText(renamed), releasedFiles()), false)
		requireProblems(t, problems, "released entry is missing")
	})
}

func TestCheckFrozenReleasedEntryFields(t *testing.T) {
	edits := []struct {
		field string
		edit  func(*entry)
		want  string
	}{
		{"schema_revision", func(e *entry) { e.revision = "v1_6_5" }, `schema_revision of a released entry changed from "v1_6_4" to "v1_6_5" in head-catalogue.txtpb`},
		{"step_message", func(e *entry) { e.step = "antigravity.v1_6_4.Other" }, `step_message of a released entry changed from "antigravity.v1_6_4.Step" to "antigravity.v1_6_4.Other"`},
		{"metadata_message", func(e *entry) { e.metadata = "antigravity.v1_6_4.Other" }, `metadata_message of a released entry changed from`},
		{"source_sha256", func(e *entry) { e.sha = "b" + goodSHA[1:] }, `source_sha256 of a released entry changed from`},
	}
	base := catalogueText(validEntry())

	for _, allow := range []bool{false, true} {
		for _, tt := range edits {
			t.Run(tt.field, func(t *testing.T) {
				changed := validEntry()
				tt.edit(&changed)

				problems := check.CheckFrozen(baseRelease(base, releasedFiles()), headRelease(catalogueText(changed), releasedFiles()), allow)

				requireProblems(t, problems, tt.want)
			})
		}
	}

	t.Run("all four fields changed", func(t *testing.T) {
		changed := validEntry()
		for _, tt := range edits {
			tt.edit(&changed)
		}
		for _, allow := range []bool{false, true} {
			problems := check.CheckFrozen(baseRelease(base, releasedFiles()), headRelease(catalogueText(changed), releasedFiles()), allow)
			requireProblems(t, problems,
				"schema_revision of a released entry changed",
				"step_message of a released entry changed",
				"metadata_message of a released entry changed",
				"source_sha256 of a released entry changed",
			)
		}
	})

	t.Run("metadata_message set where it was empty", func(t *testing.T) {
		released := validEntry()
		released.metadata = ""
		problems := check.CheckFrozen(baseRelease(catalogueText(released), releasedFiles()), headRelease(base, releasedFiles()), false)
		requireProblems(t, problems, `metadata_message of a released entry changed from "" to "antigravity.v1_6_4.Metadata"`)
	})

	t.Run("metadata_message cleared where it was set", func(t *testing.T) {
		cleared := validEntry()
		cleared.metadata = ""
		problems := check.CheckFrozen(baseRelease(base, releasedFiles()), headRelease(catalogueText(cleared), releasedFiles()), false)
		requireProblems(t, problems, `metadata_message of a released entry changed from "antigravity.v1_6_4.Metadata" to ""`)
	})

	t.Run("a new entry in head is fine", func(t *testing.T) {
		added := validEntry()
		added.appVersion = "1.7.0"
		added.revision = "v1_7_0"
		head := edited(releasedFiles(), func(m map[string]string) { m["ergaleia/third_party/antigravity/v1_7_0/a.proto"] = "x" })
		problems := check.CheckFrozen(baseRelease(base, releasedFiles()), headRelease(catalogueText(validEntry(), added), head), false)
		requireNoProblems(t, problems)
	})

	t.Run("a head entry changed while the released one is untouched is fine", func(t *testing.T) {
		added := validEntry()
		added.appVersion = "1.7.0"
		added.sha = "c" + goodSHA[1:]
		problems := check.CheckFrozen(baseRelease(base, releasedFiles()), headRelease(catalogueText(validEntry(), added), releasedFiles()), false)
		requireNoProblems(t, problems)
	})
}

func TestCheckFrozenLaterVersions(t *testing.T) {
	const where = `base-catalogue.txtpb: entry 2 (vendor "claude", app_version "2.1.132")`
	files := edited(releasedFiles(), func(m map[string]string) { m[laterDir+"/session_log.proto"] = "x" })
	released := catalogueText(validEntry(), laterEntry())
	withLaterVersions := func(later string) string {
		e := laterEntry()
		e.laterVersions = false
		return catalogueText(validEntry()) + strings.Replace(e.text(), "}\n", later+"}\n", 1)
	}

	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow-removal %v", allow), func(t *testing.T) {
			t.Run("identical entries are clean", func(t *testing.T) {
				requireNoProblems(t, check.CheckFrozen(baseRelease(released, files), headRelease(released, files), allow))
			})

			t.Run("later_versions dropped from a released entry", func(t *testing.T) {
				problems := check.CheckFrozen(baseRelease(released, files), headRelease(withLaterVersions(""), files), allow)

				requireOneProblem(t, problems, where, `later_versions of a released entry changed from "true" to "false" in head-catalogue.txtpb`)
			})

			t.Run("later_versions set to false explicitly", func(t *testing.T) {
				problems := check.CheckFrozen(baseRelease(released, files), headRelease(withLaterVersions("  later_versions: false\n"), files), allow)

				requireOneProblem(t, problems, where, `later_versions of a released entry changed from "true" to "false" in head-catalogue.txtpb`)
			})

			t.Run("later_versions added to a released entry", func(t *testing.T) {
				problems := check.CheckFrozen(baseRelease(withLaterVersions(""), files), headRelease(released, files), allow)

				requireOneProblem(t, problems, where, `later_versions of a released entry changed from "false" to "true" in head-catalogue.txtpb`)
			})
		})
	}

	t.Run("a released entry without the field equals one with false", func(t *testing.T) {
		explicit := withLaterVersions("  later_versions: false\n")
		requireNoProblems(t, check.CheckFrozen(baseRelease(withLaterVersions(""), files), headRelease(explicit, files), false))
	})

	t.Run("a new entry with later_versions in head is not frozen", func(t *testing.T) {
		added := laterEntry()
		added.vendor = "codex"
		added.appVersion = "0.162.1"
		head := edited(files, func(m map[string]string) { m["ergaleia/third_party/codex/v1/rollout.proto"] = "x" })

		problems := check.CheckFrozen(baseRelease(released, files), headRelease(released+added.text(), head), false)

		requireNoProblems(t, problems)
	})
}

func TestCheckFrozenCatalogueParsing(t *testing.T) {
	cat := catalogueText(validEntry())

	t.Run("fields the check does not read are ignored", func(t *testing.T) {
		richer := "reserved_note: \"x\"\n" + "entries {\n  vendor: \"antigravity\"\n  app_version: \"1.6.4\"\n  schema_revision: \"v1_6_4\"\n" +
			"  step_message: \"" + stepMessage + "\"\n  metadata_message: \"" + metadataMessage + "\"\n  source_sha256: \"" + goodSHA + "\"\n  future_field: \"y\"\n}\n"
		problems := check.CheckFrozen(baseRelease(richer, releasedFiles()), headRelease(cat, releasedFiles()), false)
		requireNoProblems(t, problems)
	})

	t.Run("an unparsable base catalogue is the only problem", func(t *testing.T) {
		head := edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "changed" })
		problems := check.CheckFrozen(baseRelease("entries {", releasedFiles()), headRelease("also {", head), false)
		requireProblems(t, problems, "base-catalogue.txtpb: does not parse as ergaleia.schemacatalogue.v1.Catalogue")
	})

	t.Run("an unparsable head catalogue is reported and the directories are still compared", func(t *testing.T) {
		head := edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "changed" })
		problems := check.CheckFrozen(baseRelease(cat, releasedFiles()), headRelease("entries {", head), false)
		requireProblems(t, problems,
			"head-catalogue.txtpb: does not parse as ergaleia.schemacatalogue.v1.Catalogue",
			"head/"+revisionDir+"/a.proto: file of released revision "+revisionDir+" was changed",
		)
	})

	t.Run("a base catalogue referencing a directory missing from the base tree", func(t *testing.T) {
		problems := check.CheckFrozen(baseRelease(cat, map[string]string{"README": "x"}), headRelease(cat, releasedFiles()), false)
		requireProblems(t, problems, "base/"+revisionDir+": revision directory referenced by the base catalogue does not exist")
	})

	t.Run("a base entry that names no revision directory", func(t *testing.T) {
		bad := validEntry()
		bad.vendor = "../x"
		problems := check.CheckFrozen(baseRelease(catalogueText(bad), releasedFiles()), headRelease(catalogueText(bad), releasedFiles()), false)
		requireProblems(t, problems, `vendor "../x" and schema_revision "v1_6_4" do not name a revision directory`)
	})

	t.Run("an empty base catalogue still freezes the revision directories of the base tree", func(t *testing.T) {
		head := edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "changed" })
		problems := check.CheckFrozen(baseRelease("", releasedFiles()), headRelease(cat, head), false)
		requireProblems(t, problems, "head/"+revisionDir+"/a.proto: file of released revision "+revisionDir+" was changed")
	})

	t.Run("an empty base catalogue over a base tree without revisions has nothing to freeze", func(t *testing.T) {
		head := edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "changed" })
		requireNoProblems(t, check.CheckFrozen(baseRelease("", map[string]string{"README": "x"}), headRelease(cat, head), false))
	})
}

func TestCheckFrozenUncataloguedRevisions(t *testing.T) {
	cat := catalogueText(validEntry())
	const uncatalogued = "ergaleia/third_party/antigravity/v1_5_0"
	baseFiles := func() map[string]string {
		return edited(releasedFiles(), func(m map[string]string) {
			m[uncatalogued+"/a.proto"] = "old"
			m[uncatalogued+"/sub/b.proto"] = "older"
		})
	}

	t.Run("identical trees are clean", func(t *testing.T) {
		requireNoProblems(t, check.CheckFrozen(baseRelease(cat, baseFiles()), headRelease(cat, baseFiles()), false))
	})

	tests := []struct {
		name  string
		head  func(map[string]string)
		allow bool
		want  []string
	}{
		{
			name: "a changed file",
			head: func(m map[string]string) { m[uncatalogued+"/a.proto"] = "new" },
			want: []string{"head/" + uncatalogued + "/a.proto: file of released revision " + uncatalogued + " was changed"},
		},
		{
			name:  "a changed file with removal allowed",
			head:  func(m map[string]string) { m[uncatalogued+"/a.proto"] = "new" },
			allow: true,
			want:  []string{"head/" + uncatalogued + "/a.proto: file of released revision " + uncatalogued + " was changed"},
		},
		{
			name: "a file added",
			head: func(m map[string]string) { m[uncatalogued+"/c.proto"] = "x" },
			want: []string{"head/" + uncatalogued + "/c.proto: file added to released revision " + uncatalogued},
		},
		{
			name: "a file removed",
			head: func(m map[string]string) { delete(m, uncatalogued+"/sub/b.proto") },
			want: []string{"head/" + uncatalogued + "/sub/b.proto: file of released revision " + uncatalogued + " was removed"},
		},
		{
			name: "the directory removed",
			head: func(m map[string]string) {
				delete(m, uncatalogued+"/a.proto")
				delete(m, uncatalogued+"/sub/b.proto")
			},
			want: []string{"head/" + uncatalogued + ": released revision directory was removed; removal needs a major release (--allow-removal)"},
		},
		{
			name: "the directory removed with removal allowed",
			head: func(m map[string]string) {
				delete(m, uncatalogued+"/a.proto")
				delete(m, uncatalogued+"/sub/b.proto")
			},
			allow: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := check.CheckFrozen(baseRelease(cat, baseFiles()), headRelease(cat, edited(baseFiles(), tt.head)), tt.allow)

			requireProblems(t, problems, tt.want...)
		})
	}

	t.Run("a base without an antigravity directory freezes nothing", func(t *testing.T) {
		head := map[string]string{"README": "y", uncatalogued + "/a.proto": "new", revisionDir + "/a.proto": "new"}

		requireNoProblems(t, check.CheckFrozen(baseRelease("", map[string]string{"README": "x"}), headRelease("", head), false))
	})

	t.Run("a file directly in the antigravity directory is not a revision", func(t *testing.T) {
		base := map[string]string{"ergaleia/third_party/antigravity/NOTES": "old"}
		head := map[string]string{"ergaleia/third_party/antigravity/NOTES": "new"}

		requireNoProblems(t, check.CheckFrozen(baseRelease("", base), headRelease("", head), false))
	})

	t.Run("catalogued and uncatalogued revisions are reported in sorted path order", func(t *testing.T) {
		const later = "ergaleia/third_party/antigravity/v3_0_0"
		base := edited(baseFiles(), func(m map[string]string) { m[later+"/a.proto"] = "old" })
		head := edited(base, func(m map[string]string) {
			m[later+"/a.proto"] = "new"
			m[revisionDir+"/a.proto"] = "new"
			m[uncatalogued+"/a.proto"] = "new"
		})

		problems := check.CheckFrozen(baseRelease(cat, base), headRelease(cat, head), false)

		requireProblems(t, problems,
			"head/"+uncatalogued+"/a.proto: file of released revision",
			"head/"+revisionDir+"/a.proto: file of released revision",
			"head/"+later+"/a.proto: file of released revision",
		)
	})

	t.Run("a revision both catalogued and present is reported once", func(t *testing.T) {
		head := edited(baseFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "new" })

		problems := check.CheckFrozen(baseRelease(cat, baseFiles()), headRelease(cat, head), false)

		requireProblems(t, problems, "head/"+revisionDir+"/a.proto: file of released revision "+revisionDir+" was changed")
	})
}

func TestCheckFrozenSharedRevisionIsComparedOnce(t *testing.T) {
	second := validEntry()
	second.appVersion = "1.6.5"
	cat := catalogueText(validEntry(), second)
	head := edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "changed" })

	problems := check.CheckFrozen(baseRelease(cat, releasedFiles()), headRelease(cat, head), false)

	requireProblems(t, problems, "a.proto: file of released revision")
}

func TestCheckFrozenProblemsAreInSortedPathOrder(t *testing.T) {
	cat := catalogueText(validEntry())
	base := map[string]string{
		revisionDir + "/z.proto":     "z",
		revisionDir + "/sub/y.proto": "y",
		revisionDir + "/b.proto":     "b",
		revisionDir + "/c.proto":     "c",
	}
	head := map[string]string{
		revisionDir + "/z.proto":     "z changed",
		revisionDir + "/sub/y.proto": "y",
		revisionDir + "/c.proto":     "c changed",
		revisionDir + "/a.proto":     "added",
		revisionDir + "/m.proto":     "added",
	}

	problems := check.CheckFrozen(baseRelease(cat, base), headRelease(cat, head), false)

	requireProblems(t, problems,
		revisionDir+"/a.proto: file added",
		revisionDir+"/b.proto: file of released revision "+revisionDir+" was removed",
		revisionDir+"/c.proto: file of released revision "+revisionDir+" was changed",
		revisionDir+"/m.proto: file added",
		revisionDir+"/z.proto: file of released revision "+revisionDir+" was changed",
	)
}

func TestCheckFrozenEntriesComeBeforeDirectories(t *testing.T) {
	cat := catalogueText(validEntry())
	changed := validEntry()
	changed.sha = "d" + goodSHA[1:]
	head := edited(releasedFiles(), func(m map[string]string) { m[revisionDir+"/a.proto"] = "changed" })

	problems := check.CheckFrozen(baseRelease(cat, releasedFiles()), headRelease(catalogueText(changed), head), false)

	requireProblems(t, problems, "source_sha256 of a released entry changed", "was changed")
}

func TestCheckFrozenOnDisk(t *testing.T) {
	cat := catalogueText(validEntry())
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "shared.proto"), []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	build := func(link string) check.Release {
		root := t.TempDir()
		dir := filepath.Join(root, filepath.FromSlash(revisionDir))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "a.proto"), []byte("a"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link, filepath.Join(dir, "shared.proto")); err != nil {
			t.Fatal(err)
		}
		return check.Release{Root: check.Dir{Name: root, FS: os.DirFS(root)}, Catalogue: check.File{Name: "c.txtpb", Data: []byte(cat)}}
	}
	link := filepath.Join(outside, "shared.proto")
	base, head := build(link), build(link)

	requireNoProblems(t, check.CheckFrozen(base, head, false))

	if err := os.WriteFile(link, []byte("v2"), 0o600); err != nil {
		t.Fatal(err)
	}
	baseFiles := fstest.MapFS{revisionDir + "/a.proto": {Data: []byte("a")}, revisionDir + "/shared.proto": {Data: []byte("v1")}}
	base.Root.FS = baseFiles

	requireProblems(t, check.CheckFrozen(base, head, false), "shared.proto: file of released revision "+revisionDir+" was changed")
}

type deniedFS struct{}

func (deniedFS) Open(string) (fs.File, error) { return nil, fs.ErrPermission }

func TestCheckFrozenUnreadableTree(t *testing.T) {
	cat := catalogueText(validEntry())
	readable := baseRelease(cat, releasedFiles())
	denied := check.Release{Root: check.Dir{Name: "denied", FS: deniedFS{}}, Catalogue: check.File{Name: "c.txtpb", Data: []byte(cat)}}

	t.Run("the base tree", func(t *testing.T) {
		requireProblems(t, check.CheckFrozen(denied, headRelease(cat, releasedFiles()), true),
			"denied/ergaleia/third_party: cannot read: permission denied",
			"denied/"+revisionDir+": permission denied",
		)
	})

	t.Run("the head tree is a problem even with allow-removal", func(t *testing.T) {
		problems := check.CheckFrozen(readable, denied, true)
		requireProblems(t, problems, "denied/"+revisionDir+": ")
		if got := problems[0].What; got == "" || got == "released revision directory was removed; removal needs a major release (--allow-removal)" {
			t.Errorf("What = %q, want the read error, not the removal message", got)
		}
	})
}

func TestCheckFrozenUncataloguedVendors(t *testing.T) {
	const claudeFile = laterDir + "/session_log.proto"
	cat := catalogueText(validEntry())
	files := edited(releasedFiles(), func(m map[string]string) { m[claudeFile] = "x" })

	t.Run("a revision of a vendor the catalogue does not name is frozen", func(t *testing.T) {
		head := edited(files, func(m map[string]string) { m[claudeFile] = "changed" })

		problems := check.CheckFrozen(baseRelease(cat, files), headRelease(cat, head), false)

		requireOneProblem(t, problems, "head/"+claudeFile, "file of released revision "+laterDir+" was changed")
	})

	t.Run("a file added to such a revision is a problem", func(t *testing.T) {
		head := edited(files, func(m map[string]string) { m[laterDir+"/extra.proto"] = "x" })

		problems := check.CheckFrozen(baseRelease(cat, files), headRelease(cat, head), true)

		requireOneProblem(t, problems, "head/"+laterDir+"/extra.proto", "file added to released revision "+laterDir)
	})

	t.Run("removing such a revision needs allow-removal", func(t *testing.T) {
		head := releasedFiles()

		without := check.CheckFrozen(baseRelease(cat, files), headRelease(cat, head), false)
		with := check.CheckFrozen(baseRelease(cat, files), headRelease(cat, head), true)

		requireOneProblem(t, without, "head/"+laterDir, "released revision directory was removed; removal needs a major release (--allow-removal)")
		requireNoProblems(t, with)
	})

	t.Run("an unchanged revision is clean", func(t *testing.T) {
		requireNoProblems(t, check.CheckFrozen(baseRelease(cat, files), headRelease(cat, files), false))
	})

	t.Run("files directly under the vendor root or a vendor directory are not revisions", func(t *testing.T) {
		stray := edited(releasedFiles(), func(m map[string]string) {
			m["ergaleia/third_party/README.md"] = "a"
			m["ergaleia/third_party/antigravity/NOTES.txt"] = "b"
			m["ergaleia/third_party/claude/NOTES.txt"] = "c"
		})
		head := edited(stray, func(m map[string]string) {
			m["ergaleia/third_party/README.md"] = "changed"
			delete(m, "ergaleia/third_party/antigravity/NOTES.txt")
			m["ergaleia/third_party/claude/NEW.txt"] = "d"
		})

		for _, allow := range []bool{false, true} {
			requireNoProblems(t, check.CheckFrozen(baseRelease(cat, stray), headRelease(cat, head), allow))
		}
	})

	t.Run("an unreadable vendor root is one problem naming it", func(t *testing.T) {
		base := check.Release{
			Root:      check.Dir{Name: "base", FS: failingReadDirFS{MapFS: tree(files), name: "ergaleia/third_party"}},
			Catalogue: check.File{Name: baseCatalogueName, Data: []byte(cat)},
		}

		problems := check.CheckFrozen(base, headRelease(cat, files), false)

		requireOneProblem(t, problems, "base/ergaleia/third_party", "cannot read: boom")
	})

	t.Run("an unreadable vendor directory is named and the other vendors are still checked", func(t *testing.T) {
		both := edited(files, func(m map[string]string) { m["ergaleia/third_party/codex/v1/rollout.proto"] = "x" })
		base := check.Release{
			Root:      check.Dir{Name: "base", FS: failingReadDirFS{MapFS: tree(both), name: "ergaleia/third_party/claude"}},
			Catalogue: check.File{Name: baseCatalogueName, Data: []byte(cat)},
		}
		head := edited(both, func(m map[string]string) { m["ergaleia/third_party/codex/v1/rollout.proto"] = "changed" })

		problems := check.CheckFrozen(base, headRelease(cat, head), false)

		requireProblems(t, problems,
			"base/ergaleia/third_party/claude: cannot read: boom",
			"head/ergaleia/third_party/codex/v1/rollout.proto: file of released revision ergaleia/third_party/codex/v1 was changed",
		)
	})
}

func TestCheckFrozenEmptyRevisionDirectory(t *testing.T) {
	cat := catalogueText(validEntry())
	base := fstest.MapFS{revisionDir: &fstest.MapFile{Mode: fs.ModeDir | 0o755}}
	head := fstest.MapFS{revisionDir: &fstest.MapFile{Mode: fs.ModeDir | 0o755}}

	problems := check.CheckFrozen(
		check.Release{Root: check.Dir{Name: "base", FS: base}, Catalogue: check.File{Name: baseCatalogueName, Data: []byte(cat)}},
		check.Release{Root: check.Dir{Name: "head", FS: head}, Catalogue: check.File{Name: headCatalogueName, Data: []byte(cat)}},
		false,
	)

	requireNoProblems(t, problems)
}
