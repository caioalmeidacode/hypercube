package mods

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"hypercube/internal/store"
)

func mkJar(t *testing.T, path string, files map[string]string) {
	f, _ := os.Create(path)
	zw := zip.NewWriter(f)
	for n, c := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	zw.Close()
	f.Close()
}

func TestParse(t *testing.T) {
	dir := t.TempDir()
	store.Default, _ = store.Open(dir)
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10\x00\x00\x00\x10\x08\x06\x00\x00\x00"
	mkJar(t, filepath.Join(dir, "a.jar"), map[string]string{
		"fabric.mod.json": `{"id":"sodium","name":"Sodium","version":"0.5.8","description":"A modern
rendering engine","authors":["JellySquid",{"name":"IMS"}],"icon":{"16":"a16.png","128":"assets/sodium/icon.png"}}`,
		"assets/sodium/icon.png": png,
	})
	m, err := parseJar(filepath.Join(dir, "a.jar"))
	if err != nil || m.Name != "Sodium" || len(m.Authors) != 2 || m.Icon == "" {
		t.Fatalf("fabric: %+v %v", m, err)
	}
	mkJar(t, filepath.Join(dir, "b.jar"), map[string]string{
		"META-INF/mods.toml": `modLoader="javafml" #comment
loaderVersion="[47,)"
license='MIT'
logoFile="logo.png"
[[mods]] #mod
modId="jei"
version="${file.jarVersion}"
displayName="Just Enough Items"
authors="mezz, others"
description='''
JEI is an item and recipe viewing mod.
Second line.
'''
[[dependencies.jei]]
modId="forge"
`,
		"META-INF/MANIFEST.MF": "Manifest-Version: 1.0\nImplementation-Version: 15.2.0.27\n",
		"logo.png":             png,
	})
	m, err = parseJar(filepath.Join(dir, "b.jar"))
	if m.Name != "Just Enough Items" || m.Version != "15.2.0.27" || m.Icon == "" || len(m.Authors) != 2 || m.Description == "" {
		t.Fatalf("forge: %+v", m)
	}
	t.Logf("%+v", m)
}
