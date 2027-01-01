package updater

import "testing"

func TestCompareVersionsNumericPrerelease(t *testing.T) {
	if got := CompareVersions("v0.1.0-rc.10", "v0.1.0-rc.2"); got <= 0 {
		t.Fatalf("expected v0.1.0-rc.10 > v0.1.0-rc.2, got %d", got)
	}
	if got := CompareVersions("v0.1.0-rc.2", "v0.1.0-rc.10"); got >= 0 {
		t.Fatalf("expected v0.1.0-rc.2 < v0.1.0-rc.10, got %d", got)
	}
	if got := CompareVersions("v0.1.0-rc.10", "v0.1.0"); got >= 0 {
		t.Fatalf("expected prerelease < release, got %d", got)
	}
}
