package release

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/LucasionGS/webman/internal/apperr"
)

// Version is a parsed semantic version (https://semver.org). Build metadata
// is dropped because it does not affect precedence.
type Version struct {
	Major, Minor, Patch int
	Pre                 []string // prerelease identifiers, e.g. ["alpha", "1"]; nil for a release
}

// Example: 1.2.3, v1.2.3-alpha.1, 1.2.3-rc.1+build.5
var semverRe = regexp.MustCompile(`^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// ParseVersion parses `1.2.3`, `v1.2.3` or `1.2.3-pre.1+build`.
func ParseVersion(s string) (Version, error) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Version{}, fmt.Errorf("%q is not a semantic version (expected e.g. 1.2.3 or 1.2.3-rc.1)", s)
	}
	var v Version
	var err error
	for i, dst := range []*int{&v.Major, &v.Minor, &v.Patch} {
		if *dst, err = strconv.Atoi(m[i+1]); err != nil {
			return Version{}, fmt.Errorf("%q: version number out of range", s)
		}
	}
	if m[4] != "" {
		v.Pre = strings.Split(m[4], ".")
		for _, id := range v.Pre {
			if len(id) > 1 && id[0] == '0' && isNumeric(id) {
				return Version{}, fmt.Errorf("%q: numeric prerelease identifiers must not have leading zeros", s)
			}
		}
	}
	return v, nil
}

// String formats the version without a `v` prefix.
func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if len(v.Pre) > 0 {
		s += "-" + strings.Join(v.Pre, ".")
	}
	return s
}

// Compare returns -1, 0 or 1 as v is lower than, equal to or higher than o,
// following semver precedence: a prerelease is lower than its release, and
// prerelease identifiers compare numerically when both are numbers.
func (v Version) Compare(o Version) int {
	for _, d := range [][2]int{{v.Major, o.Major}, {v.Minor, o.Minor}, {v.Patch, o.Patch}} {
		if d[0] != d[1] {
			return sign(d[0] - d[1])
		}
	}
	switch {
	case len(v.Pre) == 0 && len(o.Pre) == 0:
		return 0
	case len(v.Pre) == 0:
		return 1
	case len(o.Pre) == 0:
		return -1
	}
	for i := 0; i < len(v.Pre) && i < len(o.Pre); i++ {
		if c := comparePre(v.Pre[i], o.Pre[i]); c != 0 {
			return c
		}
	}
	return sign(len(v.Pre) - len(o.Pre))
}

// CompareVersions parses and compares two version strings (see Version.Compare).
func CompareVersions(a, b string) (int, error) {
	va, err := ParseVersion(a)
	if err != nil {
		return 0, err
	}
	vb, err := ParseVersion(b)
	if err != nil {
		return 0, err
	}
	return va.Compare(vb), nil
}

// comparePre compares one prerelease identifier pair: numeric identifiers
// compare as numbers and are lower than alphanumeric ones.
func comparePre(a, b string) int {
	an, bn := isNumeric(a), isNumeric(b)
	switch {
	case an && bn:
		if len(a) != len(b) { // no leading zeros, so the longer number is larger
			return sign(len(a) - len(b))
		}
		return strings.Compare(a, b)
	case an:
		return -1
	case bn:
		return 1
	}
	return strings.Compare(a, b)
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

// tagRe is the only tag shape the updater accepts, on both sides of sudo.
var tagRe = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// ValidTag reports whether tag is a release tag such as `v1.2.3` or `v1.2.3-rc.1`.
func ValidTag(tag string) bool {
	return len(tag) <= 64 && tagRe.MatchString(tag)
}

// NormalizeTag turns a user-supplied version (`0.2.0` or `v0.2.0`) into a
// release tag, failing with exit 2 when it is not a valid tag.
func NormalizeTag(version string) (string, error) {
	tag := strings.TrimSpace(version)
	if tag != "" && tag[0] != 'v' {
		tag = "v" + tag
	}
	if !ValidTag(tag) {
		return "", apperr.BadArg("Invalid version: %q.", version).
			WithHint("Pass a release version such as 0.2.0 or v0.2.0.")
	}
	return tag, nil
}
