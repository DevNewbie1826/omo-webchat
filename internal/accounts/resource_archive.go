package accounts

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxResourceArchiveBytes = 10 << 20

func validateSkillArchive(data []byte) error {
	if len(data) > maxResourceArchiveBytes {
		return fmt.Errorf("archive exceeds %d bytes", maxResourceArchiveBytes)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("read zip archive: %w", err)
	}
	total := int64(0)
	foundSkill := false
	for _, file := range reader.File {
		name := file.Name
		if name == "" || strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) {
			return fmt.Errorf("unsafe archive path %q", name)
		}
		components := strings.Split(name, "/")
		for index, component := range components {
			if component == ".." || component == "." || component == "" && index != len(components)-1 {
				return fmt.Errorf("unsafe archive path %q", name)
			}
		}
		mode := file.Mode()
		if mode&os.ModeSymlink != 0 || mode.Type() != 0 && !mode.IsDir() {
			return fmt.Errorf("unsupported archive entry type %q", name)
		}
		if file.UncompressedSize64 > uint64(maxResourceArchiveBytes-total) {
			return fmt.Errorf("expanded archive exceeds %d bytes", maxResourceArchiveBytes)
		}
		total += int64(file.UncompressedSize64)
		if name == "SKILL.md" || strings.Count(name, "/") == 1 && strings.HasSuffix(name, "/SKILL.md") {
			if mode.IsDir() {
				return errors.New("SKILL.md must be a regular file")
			}
			foundSkill = true
		}
	}
	if !foundSkill {
		return errors.New("skill archive must contain SKILL.md at its root or one directory below")
	}
	return nil
}

func unpackSkillArchive(data []byte, destination string) error {
	if err := validateSkillArchive(data); err != nil {
		return err
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("read zip archive: %w", err)
	}
	root, err := filepath.Abs(destination)
	if err != nil {
		return fmt.Errorf("resolve resource destination: %w", err)
	}
	total := int64(0)
	for _, file := range reader.File {
		target := filepath.Join(root, filepath.FromSlash(file.Name))
		relative, err := filepath.Rel(root, target)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return fmt.Errorf("archive entry escapes destination: %q", file.Name)
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("create archive directory: %w", err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return fmt.Errorf("create archive parent: %w", err)
		}
		input, err := file.Open()
		if err != nil {
			return fmt.Errorf("open archive entry %q: %w", file.Name, err)
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return errors.Join(fmt.Errorf("create archive entry %q: %w", file.Name, err), input.Close())
		}
		written, copyErr := io.Copy(output, io.LimitReader(input, maxResourceArchiveBytes-total+1))
		total += written
		inputErr := input.Close()
		outputErr := output.Close()
		if total > maxResourceArchiveBytes {
			copyErr = errors.Join(copyErr, fmt.Errorf("expanded archive exceeds %d bytes", maxResourceArchiveBytes))
		}
		if err := errors.Join(copyErr, inputErr, outputErr); err != nil {
			return fmt.Errorf("write archive entry %q: %w", file.Name, err)
		}
	}
	return nil
}
