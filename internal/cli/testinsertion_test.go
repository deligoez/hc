package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deligoez/hc/internal/git"
)

const insertionTestPath = "tests/SmsTest.php"

// insertionBase is an existing PHP test class with two tests.
const insertionBase = "<?php\n\nclass SmsTest\n{\n" +
	"    #[Test]\n    public function it_sends(): void\n    {\n        $sent = true;\n        $this->assertTrue($sent);\n    }\n\n" +
	"    #[Test]\n    public function it_logs(): void\n    {\n        $this->assertTrue(true);\n    }\n}\n"

// insertionTest renders one inserted test method, blank line included.
func insertionTest(name string) string {
	return "    #[Test]\n    public function " + name + "(): void\n    {\n        $this->assertFalse(false);\n    }\n\n"
}

// insertionAfter edits both existing tests' bodies and inserts the given
// tests between them, in one pass. The edit in it_sends stays off its last
// line: git slides an insertion up over the repeated "}" and blank lines,
// and an edit there would fuse with it into one hunk.
func insertionAfter(names ...string) string {
	var b strings.Builder
	b.WriteString("<?php\n\nclass SmsTest\n{\n" +
		"    #[Test]\n    public function it_sends(): void\n    {\n        $sent = send();\n        $this->assertTrue($sent);\n    }\n\n")
	for _, n := range names {
		b.WriteString(insertionTest(n))
	}
	b.WriteString("    #[Test]\n    public function it_logs(): void\n    {\n        $this->assertTrue($logged);\n    }\n}\n")
	return b.String()
}

// insertionRepo commits insertionBase under `*.php diff=php`, then commits
// after over it, and returns the runner and the second commit's content.
func insertionRepo(t *testing.T, path, after string) *git.Runner {
	t.Helper()
	dir := t.TempDir()
	r := initRepo(t, dir)
	must(t, os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.php diff=php\n"), 0o644))
	must(t, os.MkdirAll(filepath.Join(dir, filepath.Dir(path)), 0o755))
	f := filepath.Join(dir, path)
	must(t, os.WriteFile(f, []byte(insertionBase), 0o644))
	must(t, run(r, "add", "-A"))
	must(t, run(r, "commit", "-qm", "add SmsTest"))
	must(t, os.WriteFile(f, []byte(after), 0o644))
	must(t, run(r, "commit", "-qam", "test: cover the opt-out"))
	return r
}

// TestLogSplitsInsertedTestsPerTest: three tests written in one pass into an
// existing test file are one -U0 insertion hunk; hc log exposes one hunk per
// test, and the body edits around them keep their place in a file-wide
// numbering.
func TestLogSplitsInsertedTestsPerTest(t *testing.T) {
	r := insertionRepo(t, insertionTestPath, insertionAfter("it_a", "it_b", "it_c"))
	out, acErr := runLog(r, "HEAD~1..HEAD", false)
	if acErr != nil {
		t.Fatalf("runLog: %v", acErr)
	}
	hunks := out.Commits[0].Files[0].Hunks
	want := []string{"it_sends", "it_a", "it_b", "it_c", "it_logs"}
	if len(hunks) != len(want) {
		t.Fatalf("want %d hunks, got %d: %+v", len(want), len(hunks), hunks)
	}
	for i, h := range hunks {
		if h.Index != i {
			t.Errorf("hunk %d carries index %d", i, h.Index)
		}
		if !strings.Contains(h.Section, want[i]+"(") {
			t.Errorf("hunk %d section = %q, want %s", i, h.Section, want[i])
		}
	}
	for i := 1; i <= 3; i++ {
		if !strings.HasPrefix(strings.TrimPrefix(hunks[i].Content, "+"), "    #[Test]") {
			t.Errorf("hunk %d must start at its #[Test] attribute:\n%s", i, hunks[i].Content)
		}
	}
}

// TestSplitHunksDraftsOneCommitPerInsertedTest: hc split --hunks turns the
// pieces into one draft commit per new test, beside the body edits.
func TestSplitHunksDraftsOneCommitPerInsertedTest(t *testing.T) {
	r := insertionRepo(t, insertionTestPath, insertionAfter("it_a", "it_b", "it_c"))
	rp, _, acErr := runSplit(r, "HEAD~1..HEAD", "{section}", true)
	if acErr != nil {
		t.Fatalf("runSplit: %v", acErr)
	}
	commits := rp.Rewrites[0].Commits
	want := []string{"it_sends", "it_a", "it_b", "it_c", "it_logs"}
	if len(commits) != len(want) {
		t.Fatalf("want %d draft commits, got %d: %+v", len(want), len(commits), commits)
	}
	for i, c := range commits {
		if c.Message != want[i] {
			t.Errorf("commit %d message = %q, want %s", i, c.Message, want[i])
		}
		if hunks := c.Files[0].Hunks; len(hunks) != 1 || hunks[0] != i {
			t.Errorf("commit %d hunks = %v, want [%d]", i, hunks, i)
		}
	}
}
