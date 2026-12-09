package release

import (
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"v0.1.0", "0.1.0", 0},
		{"0.2.0", "0.1.0", 1},
		{"0.1.0", "0.2.0", -1},
		{"1.0.0", "0.9.9", 1},
		{"0.10.0", "0.9.0", 1},
		{"1.0.0-alpha", "1.0.0", -1},
		{"1.0.0", "1.0.0-rc.1", 1},
		// The semver.org precedence example, in order.
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-alpha.beta", "1.0.0-beta", -1},
		{"1.0.0-beta", "1.0.0-beta.2", -1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-beta.11", "1.0.0-rc.1", -1},
		{"1.0.0-rc.1", "1.0.0", -1},
		{"1.0.0+build.1", "1.0.0+build.2", 0},
		{"2.0.0-alpha.0", "1.9.9", 1},
	}
	for _, c := range cases {
		got, err := CompareVersions(c.a, c.b)
		if err != nil {
			t.Fatalf("CompareVersions(%q, %q): %v", c.a, c.b, err)
		}
		if got != c.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if back, _ := CompareVersions(c.b, c.a); back != -c.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", c.b, c.a, back, -c.want)
		}
	}
	for _, bad := range []string{"", "1", "1.2", "1.2.3.4", "01.2.3", "1.2.3-", "1.2.3-01", "x1.2.3", "dev"} {
		if _, err := ParseVersion(bad); err == nil {
			t.Errorf("ParseVersion(%q) succeeded, want an error", bad)
		}
	}
	if v, _ := ParseVersion("v1.2.3-rc.1+b5"); v.String() != "1.2.3-rc.1" {
		t.Errorf("String() = %q", v.String())
	}
}

func TestValidTag(t *testing.T) {
	good := []string{"v0.1.0", "v10.20.30", "v1.0.0-rc.1", "v1.0.0-alpha-2.x"}
	bad := []string{"", "0.1.0", "v0.1", "v0.1.0+build", "v0.1.0-", "v0.1.0/../x", "v0.1.0 ", "v0.1.0\n", "V0.1.0", "v0.1.0-a_b", "v0.1.0;rm"}
	for _, tag := range good {
		if !ValidTag(tag) {
			t.Errorf("ValidTag(%q) = false, want true", tag)
		}
	}
	for _, tag := range bad {
		if ValidTag(tag) {
			t.Errorf("ValidTag(%q) = true, want false", tag)
		}
	}
	for in, want := range map[string]string{"0.2.0": "v0.2.0", "v0.2.0": "v0.2.0", " 1.0.0-rc.1 ": "v1.0.0-rc.1"} {
		if got, err := NormalizeTag(in); err != nil || got != want {
			t.Errorf("NormalizeTag(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := NormalizeTag("latest"); err == nil {
		t.Error("NormalizeTag(latest) succeeded, want an error")
	}
}

func TestParseSums(t *testing.T) {
	x64 := "3b1f4b6e2ac0ad0c5c9b2f5c1d0e0f1a2b3c4d5e6f708192a3b4c5d6e7f80912"
	arm := "AB1F4B6E2AC0AD0C5C9B2F5C1D0E0F1A2B3C4D5E6F708192A3B4C5D6E7F80912"
	data := []byte(x64 + "  webman-linux_x64\n" + arm + " *webman-linux_arm64\r\n\n")
	sums, err := ParseSums(data)
	if err != nil {
		t.Fatal(err)
	}
	if sums["webman-linux_x64"] != x64 {
		t.Errorf("x64 = %q", sums["webman-linux_x64"])
	}
	if want := "ab1f4b6e2ac0ad0c5c9b2f5c1d0e0f1a2b3c4d5e6f708192a3b4c5d6e7f80912"; sums["webman-linux_arm64"] != want {
		t.Errorf("arm64 = %q, want lower-cased %q", sums["webman-linux_arm64"], want)
	}
	for _, bad := range []string{
		"",
		"\n\n",
		"abc  webman-linux_x64\n",
		x64 + "\n",
		x64[:63] + "z  webman-linux_x64\n",
	} {
		if _, err := ParseSums([]byte(bad)); err == nil {
			t.Errorf("ParseSums(%q) succeeded, want an error", bad)
		}
	}
}

func TestBinaryAsset(t *testing.T) {
	rel := &Release{TagName: "v0.2.0", Assets: []Asset{
		{Name: "SHA256SUMS"},
		{Name: "webman-linux_x64", DownloadURL: "https://example.invalid/x64"},
		{Name: "webman-linux_arm64", DownloadURL: "https://example.invalid/arm64"},
	}}
	for _, p := range []string{"linux_x64", "linux_arm64"} {
		a, err := rel.BinaryAsset(p)
		if err != nil || a.Name != "webman-"+p {
			t.Errorf("BinaryAsset(%q) = %v, %v", p, a, err)
		}
	}
	if _, err := rel.BinaryAsset("linux_x86"); err == nil {
		t.Error("BinaryAsset(linux_x86) succeeded, want an error")
	}
	if a := rel.Asset("webman-linux_x64.sig"); a != nil {
		t.Errorf("Asset matched by prefix: %v", a)
	}
}
