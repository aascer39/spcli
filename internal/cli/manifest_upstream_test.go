package cli

import "testing"

func TestParseBucketApp(t *testing.T) {
	cases := []struct {
		in     string
		bucket string
		app    string
		ok     bool
	}{
		{"extras/magpie-ai", "extras", "magpie-ai", true},
		{"main/draw.io", "main", "draw.io", true},
		{"versions/python313", "versions", "python313", true},
		{"extras/foo+bar", "extras", "foo+bar", true},
		{"--from-bucket", "", "", false},
		{"extras/", "", "", false},
		{"./bucket/foo.json", "", "", false},
		{"extras/a/b", "", "", false},
	}
	for _, c := range cases {
		b, a, ok := parseBucketApp(c.in)
		if ok != c.ok || b != c.bucket || a != c.app {
			t.Errorf("parseBucketApp(%q) = (%q, %q, %v), want (%q, %q, %v)",
				c.in, b, a, ok, c.bucket, c.app, c.ok)
		}
	}
}

func TestLooksLikePath(t *testing.T) {
	for _, p := range []string{"./bucket/foo.json", "C:\\tmp\\foo.json", `bucket\foo`, ".\\x", "foo.json"} {
		if !looksLikePath(p) {
			t.Errorf("looksLikePath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"extras/magpie-ai", "main/uv"} {
		if looksLikePath(p) {
			t.Errorf("looksLikePath(%q) = true, want false", p)
		}
	}
}
