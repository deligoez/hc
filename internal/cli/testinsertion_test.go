package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deligoez/hc/internal/diff"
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

// TestRewriteAppliesInsertedTestsOutOfOrder: the pieces share one old-side
// position, so a rewrite that commits the LAST inserted test first must still
// place every test where it was written, and end byte-identical.
func TestRewriteAppliesInsertedTestsOutOfOrder(t *testing.T) {
	after := insertionAfter("it_a", "it_b", "it_c")
	r := insertionRepo(t, insertionTestPath, after)
	sha, err := r.ResolveSHA("HEAD")
	must(t, err)

	planJSON := `{"rewrites":[{"commit":"` + sha + `","commits":[
		{"message":"test: it_c","files":[{"path":"` + insertionTestPath + `","hunks":[3]}]},
		{"message":"test: it_a","files":[{"path":"` + insertionTestPath + `","hunks":[1]}]},
		{"message":"test: the rest","files":[{"path":"` + insertionTestPath + `","hunks":[0,2,4]}]}]}]}`
	res, acErr := runRewrite([]byte(planJSON), r, rewriteOpts{})
	if acErr != nil {
		t.Fatalf("runRewrite: %v | %s", acErr, acErr.Hint)
	}
	if !res.TreeIdentical || res.Summary.Replacements != 3 {
		t.Fatalf("unexpected result: %+v", res)
	}

	first, err := r.Run("show", "HEAD~2:"+insertionTestPath)
	must(t, err)
	if first != strings.Replace(insertionBase, "    #[Test]\n    public function it_logs", insertionTest("it_c")+"    #[Test]\n    public function it_logs", 1) {
		t.Errorf("first replacement must hold only it_c, before it_logs:\n%s", first)
	}
	second, err := r.Run("show", "HEAD~1:"+insertionTestPath)
	must(t, err)
	if strings.Index(second, "it_a(") > strings.Index(second, "it_c(") || strings.Contains(second, "it_b(") {
		t.Errorf("second replacement must hold it_a above it_c and no it_b:\n%s", second)
	}
	final, err := r.Run("show", "HEAD:"+insertionTestPath)
	must(t, err)
	if final != after {
		t.Errorf("final content must be byte-identical to the original")
	}
}

// TestInsertionStaysWholeWhereItShould: a single inserted test has nothing to
// split, and a file that is not a test file keeps git's hunks -- the split is
// the one-commit-per-new-test rule, not a per-function one.
func TestInsertionStaysWholeWhereItShould(t *testing.T) {
	cases := []struct {
		name, path, after string
	}{
		{"one inserted test", insertionTestPath, insertionAfter("it_a")},
		{"not a test file", "src/Sms.php", insertionAfter("it_a", "it_b", "it_c")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := insertionRepo(t, c.path, c.after)
			out, acErr := runLog(r, "HEAD~1..HEAD", false)
			if acErr != nil {
				t.Fatalf("runLog: %v", acErr)
			}
			if hunks := out.Commits[0].Files[0].Hunks; len(hunks) != 3 {
				t.Errorf("want git's 3 hunks, got %d", len(hunks))
			}
		})
	}
}

// TestWorkingTreeKeepsInsertedTestsWhole: the expansion is for history only.
// hc diff, hc plan and hc run share git's hunk indices, so the same insertion
// left uncommitted stays one hunk there.
func TestWorkingTreeKeepsInsertedTestsWhole(t *testing.T) {
	dir := t.TempDir()
	r := initRepo(t, dir)
	must(t, os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.php diff=php\n"), 0o644))
	must(t, os.MkdirAll(filepath.Join(dir, "tests"), 0o755))
	f := filepath.Join(dir, insertionTestPath)
	must(t, os.WriteFile(f, []byte(insertionBase), 0o644))
	must(t, run(r, "add", "-A"))
	must(t, run(r, "commit", "-qm", "add SmsTest"))
	must(t, os.WriteFile(f, []byte(insertionAfter("it_a", "it_b", "it_c")), 0o644))
	result, err := runDiff(r)
	if err != nil {
		t.Fatalf("runDiff: %v", err)
	}
	if hunks := result.Files[0].Hunks; len(hunks) != 3 {
		t.Errorf("hc diff must keep git's 3 hunks, got %d", len(hunks))
	}
}

// TestRewriteTestsAppendedToTheClass: tests appended after the last method
// are the most common shape. Committed in reverse, every intermediate file
// must stay brace-balanced and the result byte-identical.
func TestRewriteTestsAppendedToTheClass(t *testing.T) {
	after := strings.TrimSuffix(insertionBase, "}\n") + "\n" +
		strings.TrimSuffix(insertionTest("it_a")+insertionTest("it_b"), "\n") + "}\n"
	r := insertionRepo(t, insertionTestPath, after)
	out, acErr := runLog(r, "HEAD~1..HEAD", false)
	if acErr != nil {
		t.Fatalf("runLog: %v", acErr)
	}
	if hunks := out.Commits[0].Files[0].Hunks; len(hunks) != 2 {
		t.Fatalf("want one hunk per appended test, got %d: %+v", len(hunks), hunks)
	}
	sha, err := r.ResolveSHA("HEAD")
	must(t, err)
	planJSON := `{"rewrites":[{"commit":"` + sha + `","commits":[
		{"message":"test: it_b","files":[{"path":"` + insertionTestPath + `","hunks":[1]}]},
		{"message":"test: it_a","files":[{"path":"` + insertionTestPath + `","hunks":[0]}]}]}]}`
	res, acErr := runRewrite([]byte(planJSON), r, rewriteOpts{})
	if acErr != nil {
		t.Fatalf("runRewrite: %v | %s", acErr, acErr.Hint)
	}
	if !res.TreeIdentical {
		t.Fatalf("unexpected result: %+v", res)
	}
	first, err := r.Run("show", "HEAD~1:"+insertionTestPath)
	must(t, err)
	if strings.Count(first, "{") != strings.Count(first, "}") || strings.Contains(first, "it_a(") {
		t.Errorf("first replacement must be balanced and hold only it_b:\n%s", first)
	}
	final, err := r.Run("show", "HEAD:"+insertionTestPath)
	must(t, err)
	if final != after {
		t.Errorf("final content must be byte-identical to the original")
	}
}

// TestMayHoldTwoTests pins the probe precheck: it must pass every insertion
// the split can cut (two test declarations, by name or by attribute) and
// reject the ones it cannot, such as a test plus a helper or a body of calls.
func TestMayHoldTwoTests(t *testing.T) {
	added := func(text string) []diff.Line {
		var lines []diff.Line
		for _, l := range strings.SplitAfter(text, "\n") {
			if l != "" {
				lines = append(lines, diff.Line{Op: diff.OpAdd, Content: l})
			}
		}
		return lines
	}
	cases := []struct {
		name, text string
		want       bool
	}{
		{"two PHP tests", insertionTest("it_a") + insertionTest("it_b"), true},
		{"two attributed tests", "    #[Test]\n    public function sends(): void {}\n    #[Test]\n    public function logs(): void {}\n", true},
		{"two Go tests", "func TestA(t *testing.T) {\n}\n\nfunc TestB(t *testing.T) {\n}\n", true},
		{"a test and a helper", insertionTest("it_a") + "    private function makeSms(): Sms\n    {\n        return new Sms();\n    }\n", false},
		{"a body of calls", "        $this->assertTrue($a);\n        $this->assertFalse($b);\n", false},
	}
	for _, c := range cases {
		if got := mayHoldTwoTests(added(c.text)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
