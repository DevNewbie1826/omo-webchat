package accounts

import (
	"archive/zip"
	"bytes"
	"os"
	"testing"
)

func TestResourceInstallValidatesSkillArchives(t *testing.T) {
	valid := makeZip(t, map[string]string{"demo/SKILL.md": "# Demo\n"})
	if err := validateSkillArchive(valid); err != nil {
		t.Fatalf("valid skill archive rejected: %v", err)
	}

	cases := []struct {
		name    string
		archive []byte
	}{
		{name: "parent traversal", archive: makeZip(t, map[string]string{"../evil/SKILL.md": "# Evil\n"})},
		{name: "missing skill manifest", archive: makeZip(t, map[string]string{"demo/readme.txt": "no skill"})},
		{name: "symlink", archive: makeSymlinkZip(t)},
		{name: "oversized archive", archive: bytes.Repeat([]byte{'x'}, maxResourceArchiveBytes+1)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := validateSkillArchive(testCase.archive); err == nil {
				t.Fatalf("unsafe archive accepted")
			}
		})
	}
}

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range files {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func makeSymlinkZip(t *testing.T) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	header := &zip.FileHeader{Name: "demo/SKILL.md"}
	header.SetMode(os.ModeSymlink | 0o777)
	file, err := writer.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("../outside")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
