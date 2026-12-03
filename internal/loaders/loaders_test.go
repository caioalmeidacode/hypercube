package loaders

import "testing"

func TestVersions(t *testing.T) {
	if neoforgeMC("21.1.77") != "1.21.1" || neoforgeMC("21.0.10-beta") != "1.21" || neoforgeMC("26.1.0.5") != "26.1" {
		t.Fatal("neoforge mapping")
	}
	if cmpVersion("1.20.1-47.10.0", "1.20.1-47.9.3") <= 0 {
		t.Fatal("cmp")
	}
}
