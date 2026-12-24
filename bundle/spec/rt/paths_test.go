package rt

import "testing"

func TestSlashSep(t *testing.T) {
	for _, c := range []struct {
		in   string
		sep  rune
		want string
	}{
		{`C:\b\x\databricks.yml`, '\\', "C:/b/x/databricks.yml"},
		{`C:\b/x\a.yml`, '\\', "C:/b/x/a.yml"},
		{"/b/x/databricks.yml", '/', "/b/x/databricks.yml"},
		{`/b/odd\name.yml`, '/', `/b/odd\name.yml`},
	} {
		if got := SlashSep(c.in, c.sep); got != c.want {
			t.Errorf("SlashSep(%q, %q) = %q, want %q", c.in, c.sep, got, c.want)
		}
	}
}

func TestAncestorsOfSlashPath(t *testing.T) {
	got := Ancestors(Some("C:/b/x/a.yml")).V
	want := []string{"C:/b/x", "C:/b", "C:", "."}
	if len(got) != len(want) {
		t.Fatalf("Ancestors = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Ancestors = %q, want %q", got, want)
		}
	}
}
