package verrange

import "testing"

func TestSatisfies(t *testing.T) {
	cases := []struct {
		version, spec string
		ok, known     bool
	}{
		{"0.8.9", "*", true, true},
		{"0.8.9", "", true, true},
		{"0.8.9+mc26.1.1", "0.9.x", false, true}, // Iris needs Sodium 0.9.x
		{"0.9.2+mc26.3", "0.9.x", true, true},
		{"0.9.2", ">=0.9.0", true, true},
		{"0.8.9", ">=0.9.0", false, true},
		{"1.4.0", ">=1.2 <2", true, true},
		{"2.0.0", ">=1.2 <2", false, true},
		{"1.2.9", "~1.2", true, true},
		{"1.3.0", "~1.2", false, true},
		{"1.9.0", "^1.2.3", true, true},
		{"2.0.0", "^1.2.3", false, true},
		{"1.2.0", "^1.2.3", false, true},
		{"3.0.0", "1.0.0 || >=3", true, true},
		{"2.0.0", "1.0.0 || >=3", false, true},
		{"1.0.0-beta.1", ">=1.0.0", false, true},
		{"1.0.0", "=1.0", true, true},
		// Forge / NeoForge Maven ranges.
		{"47.1.0", "[47,)", true, true},
		{"46.0.0", "[47,)", false, true},
		{"1.20.4", "[1.20,1.21)", true, true},
		{"1.21", "[1.20,1.21)", false, true},
		{"1.21", "[1.20,1.21]", true, true},
		{"2.0", "(,1.0],[1.5,)", true, true},
		{"1.2", "(,1.0],[1.5,)", false, true},
		// Unknown is never a mismatch.
		{"snapshot-26w10a", ">=1.0", true, false},
		{"1.0", ">=banana", true, false},
		{"1.0", "[1.0", true, false},
	}
	for _, c := range cases {
		ok, known := Satisfies(c.version, c.spec)
		if ok != c.ok || known != c.known {
			t.Errorf("Satisfies(%q, %q) = %v,%v want %v,%v", c.version, c.spec, ok, known, c.ok, c.known)
		}
	}
}
