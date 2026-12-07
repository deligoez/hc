package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// diffPHPEdit commits before as Sms.php under `*.php diff=php`, writes after
// over it, and returns the working-tree diff.
func diffPHPEdit(t *testing.T, before, after string) *diffResult {
	t.Helper()
	dir := t.TempDir()
	r := initRepo(t, dir)
	must(t, os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.php diff=php\n"), 0o644))
	f := filepath.Join(dir, "Sms.php")
	must(t, os.WriteFile(f, []byte(before), 0o644))
	must(t, run(r, "add", "-A"))
	must(t, run(r, "commit", "-m", "add Sms.php"))
	must(t, os.WriteFile(f, []byte(after), 0o644))
	result, err := runDiff(r)
	if err != nil {
		t.Fatalf("runDiff: %v", err)
	}
	return result
}

// assertOneSection checks that every hunk of Sms.php reads as want, that the
// draft plan keeps them in one commit, and that bundling them does not warn.
func assertOneSection(t *testing.T, result *diffResult, want string) {
	t.Helper()
	hunks := result.Files[0].Hunks
	if len(hunks) < 2 {
		t.Fatalf("want at least 2 hunks, got %d", len(hunks))
	}
	indices := make([]int, len(hunks))
	for i, h := range hunks {
		indices[i] = i
		if got := hunkSectionLabel("Sms.php", h); got != want {
			t.Errorf("hunk %d label = %q, want %s (section %q)", i, got, want, h.Section)
		}
	}
	if p, _ := buildDraftPlan(result); len(p.Commits) != 1 {
		t.Errorf("hc plan drafted %d commits, want 1", len(p.Commits))
	}
	if w := multiSectionWarning(singleCommitPlan("Sms.php", indices...), result.Files); w != "" {
		t.Errorf("one method's docblock and body must not warn, got: %s", w)
	}
}

// TestNewDocblockStaysWithItsMethod covers the reported shape: a docblock
// added above an existing method plus a change to that method's body. Git
// labels the docblock hunk with the PREVIOUS method, because that is the
// nearest declaration before it.
func TestNewDocblockStaysWithItsMethod(t *testing.T) {
	before := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n"
	after := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    /**\n     * @see SmsTest::it_skips_the_link()\n     */\n" +
		"    protected function generateText(): string\n    {\n" +
		"        if ($this->disabled()) {\n            return '';\n        }\n\n" +
		"        return 'x';\n    }\n}\n"
	assertOneSection(t, diffPHPEdit(t, before, after), "generateText")
}

// TestDocblockLineStaysWithItsMethod: one @see line added inside an existing
// docblock, plus a guard in the method's body. The rest of the docblock sits
// below the hunk, between it and the declaration.
func TestDocblockLineStaysWithItsMethod(t *testing.T) {
	before := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    /**\n     * @see SmsTest::it_sends_the_link()\n     */\n" +
		"    public function sendLink(): void\n    {\n        $this->send();\n    }\n}\n"
	after := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    /**\n     * @see SmsTest::it_sends_the_link()\n     * @see SmsTest::it_skips_the_link()\n     */\n" +
		"    public function sendLink(): void\n    {\n" +
		"        if ($this->disabled()) {\n            return;\n        }\n\n" +
		"        $this->send();\n    }\n}\n"
	assertOneSection(t, diffPHPEdit(t, before, after), "sendLink")
}

// TestRemovedDocblockStaysWithItsMethod: deleting a method's docblock leaves
// a hunk with no added lines; it still belongs to the method below it.
func TestRemovedDocblockStaysWithItsMethod(t *testing.T) {
	before := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    /**\n     * Builds the text.\n     */\n" +
		"    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n"
	after := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    protected function generateText(): string\n    {\n        return 'y';\n    }\n}\n"
	assertOneSection(t, diffPHPEdit(t, before, after), "generateText")
}

// TestDocblockFollowsARename: the docblock and the declaration it sits on
// change in separate hunks, renaming the method. Both hunks take the NEW
// name, which only the post-image holds.
func TestDocblockFollowsARename(t *testing.T) {
	before := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    /**\n     * Builds the text.\n     *\n     * Short form.\n     */\n" +
		"    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n"
	after := "<?php\n\nclass Sms\n{\n" +
		"    protected function mobileLink(string $c): ?string\n    {\n        return null;\n    }\n\n" +
		"    /**\n     * Builds the SMS text.\n     *\n     * Short form.\n     */\n" +
		"    protected function buildText(): string\n    {\n        return 'x';\n    }\n}\n"
	assertOneSection(t, diffPHPEdit(t, before, after), "buildText")
}

// TestDecoratedNewMethodTakesItsOwnName: a test method inserted between two
// others leads with its attribute, so git labels the hunk with the method
// above. The declaration is inside the hunk, after the decoration.
func TestDecoratedNewMethodTakesItsOwnName(t *testing.T) {
	before := "<?php\n\nclass SmsTest\n{\n" +
		"    #[Test]\n    public function it_sends(): void\n    {\n        $this->assertTrue(true);\n    }\n\n" +
		"    #[Test]\n    public function it_logs(): void\n    {\n        $this->assertTrue(true);\n    }\n}\n"
	after := "<?php\n\nclass SmsTest\n{\n" +
		"    #[Test]\n    public function it_sends(): void\n    {\n        $this->assertTrue(true);\n    }\n\n" +
		"    /** Covers the opt-out. */\n    #[Test]\n    public function it_skips(): void\n    {\n        $this->assertFalse(false);\n    }\n\n" +
		"    #[Test]\n    public function it_logs(): void\n    {\n        $this->assertTrue(true);\n    }\n}\n"
	hunks := diffPHPEdit(t, before, after).Files[0].Hunks
	if len(hunks) != 1 {
		t.Fatalf("want 1 hunk, got %d", len(hunks))
	}
	if got := hunkSectionLabel("Sms.php", hunks[0]); got != "it_skips" {
		t.Errorf("label = %q, want it_skips (section %q)", got, hunks[0].Section)
	}
}

// TestDecorationWithoutDeclarationKeepsGitLabel pins where the walk stops:
// decoration followed by anything but a declaration, decoration separated
// from the declaration by a blank line, and a hunk that also deletes real
// code all keep git's label -- here the method above, mobileLink.
func TestDecorationWithoutDeclarationKeepsGitLabel(t *testing.T) {
	head := "<?php\n\nclass Sms\n{\n    protected function mobileLink(string $c): ?string\n    {\n"
	tail := "        return null;\n    }\n\n" +
		"    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n"
	cases := []struct{ name, before, after string }{
		{
			name:   "comment above a statement",
			before: head + tail,
			after:  head + "        // Nothing to link yet.\n" + tail,
		},
		{
			name:   "comment before a closing brace",
			before: head + "        return null;\n    }\n\n    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n",
			after:  head + "        return null;\n        // Done.\n    }\n\n    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n",
		},
		{
			name:   "blank line between comment and declaration",
			before: head + tail,
			after:  head + "        return null;\n    }\n\n    // Text helpers.\n\n    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n",
		},
		{
			// The hunk starts with decoration but also deletes a property,
			// which is real code: the docblock that replaced both must not
			// carry the hunk down to generateText.
			name:   "decoration replacing a deleted property",
			before: head + "        return null;\n    }\n\n    /** Default text. */\n    protected $text = 'x';\n    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n",
			after:  head + "        return null;\n    }\n\n    /** Builds the text. */\n    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hunks := diffPHPEdit(t, c.before, c.after).Files[0].Hunks
			if len(hunks) != 1 {
				t.Fatalf("want 1 hunk, got %d", len(hunks))
			}
			if got := hunkSectionLabel("Sms.php", hunks[0]); got != "mobileLink" {
				t.Errorf("label = %q, want mobileLink (section %q)", got, hunks[0].Section)
			}
		})
	}
}

// TestLogNewDocblockStaysWithItsMethod: hc log (and so hc split --hunks)
// reads the base from the parent commit, and must reach the declaration
// below the docblock too.
func TestLogNewDocblockStaysWithItsMethod(t *testing.T) {
	dir := t.TempDir()
	r := initRepo(t, dir)
	must(t, os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.php diff=php\n"), 0o644))
	f := filepath.Join(dir, "Sms.php")
	must(t, os.WriteFile(f, []byte("<?php\n\nclass Sms\n{\n"+
		"    protected function mobileLink(): ?string\n    {\n        return null;\n    }\n\n"+
		"    protected function generateText(): string\n    {\n        return 'x';\n    }\n}\n"), 0o644))
	must(t, run(r, "add", "-A"))
	must(t, run(r, "commit", "-m", "add Sms.php"))
	must(t, os.WriteFile(f, []byte("<?php\n\nclass Sms\n{\n"+
		"    protected function mobileLink(): ?string\n    {\n        return null;\n    }\n\n"+
		"    /** Builds the text. */\n"+
		"    protected function generateText(): string\n    {\n        return 'y';\n    }\n}\n"), 0o644))
	must(t, run(r, "commit", "-am", "document generateText"))

	out, acErr := runLog(r, "HEAD~1..HEAD", false)
	if acErr != nil {
		t.Fatalf("runLog: %v", acErr)
	}
	hunks := out.Commits[0].Files[0].Hunks
	if len(hunks) != 2 {
		t.Fatalf("want 2 hunks, got %d", len(hunks))
	}
	for i, h := range hunks {
		if h.Section != "protected function generateText(): string" {
			t.Errorf("hunk %d section = %q, want generateText's declaration", i, h.Section)
		}
	}
}
