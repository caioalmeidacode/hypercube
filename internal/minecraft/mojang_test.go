package minecraft

import "testing"

func TestMavenPath(t *testing.T) {
	if MavenPath("net.fabricmc:fabric-loader:0.15.0") != "net/fabricmc/fabric-loader/0.15.0/fabric-loader-0.15.0.jar" {
		t.Fatal("maven")
	}
}
