//go:build linux

package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
	"golang.org/x/sys/unix"
)

// workerRequest is what the root supervisor sends the dropped worker on
// stdin; Path and Dst are already confined relative to the user's home, or
// to RootDir for clone-project-as.
type workerRequest struct {
	Op            privproto.Op `json:"op"`
	HomesDir      string       `json:"homesDir"`
	RootDir       string       `json:"rootDir,omitempty"`
	Username      string       `json:"username"`
	Path          string       `json:"path,omitempty"`
	Dst           string       `json:"dst,omitempty"`
	ContentBase64 string       `json:"contentBase64,omitempty"`
	Mode          uint32       `json:"mode,omitempty"`
	MaxBytes      int64        `json:"maxBytes,omitempty"`
	Recursive     bool         `json:"recursive,omitempty"`
	ZipBase64     string       `json:"zipBase64,omitempty"`
	SourceFD      bool         `json:"sourceFd,omitempty"`
	URL           string       `json:"url,omitempty"`
	GitPath       string       `json:"gitPath,omitempty"`
}

type workerResponse struct {
	OK       bool            `json:"ok"`
	Result   json.RawMessage `json:"result,omitempty"`
	Error    string          `json:"error,omitempty"`
	Rejected bool            `json:"rejected,omitempty"`
}

// workerSourceFD is the inherited source descriptor (exec ExtraFiles[0]).
const workerSourceFD = 3

func runFileWorker(stdin io.Reader, stdout io.Writer) int {
	syscall.Umask(0)
	result, err := workerMain(stdin)
	resp := workerResponse{OK: err == nil}
	if err != nil {
		resp.Error = err.Error()
		resp.Rejected = errors.Is(err, privproto.ErrRejected) || errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EEXIST)
	} else if resp.Result, err = json.Marshal(result); err != nil {
		resp = workerResponse{Error: err.Error()}
	}
	if err := json.NewEncoder(stdout).Encode(resp); err != nil {
		return 1
	}
	return 0
}

func workerMain(stdin io.Reader) (any, error) {
	var req workerRequest
	if err := json.NewDecoder(io.LimitReader(stdin, 2*privproto.MaxFrameBytes)).Decode(&req); err != nil {
		return nil, fmt.Errorf("decode worker request: %w", err)
	}
	if req.Op == privproto.OpCloneProjectAs {
		return nil, execCloneProject(req)
	}
	homesFD, err := openTrustedDir(req.HomesDir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(homesFD)
	homeFD, err := openBeneath(homesFD, req.Username, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}
	defer unix.Close(homeFD)
	return runWorkerOp(homeFD, req)
}

func runWorkerOp(homeFD int, req workerRequest) (any, error) {
	switch req.Op {
	case privproto.OpWriteFileAs:
		content, err := base64.StdEncoding.DecodeString(req.ContentBase64)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"written": true}, writeFileBeneath(homeFD, req.Path, content, req.Mode)
	case privproto.OpReadFileAs:
		content, err := readFileBeneath(homeFD, req.Path, req.MaxBytes)
		return privproto.ReadFileResult{ContentBase64: base64.StdEncoding.EncodeToString(content)}, err
	case privproto.OpListDirAs:
		entries, err := listDirBeneath(homeFD, req.Path)
		return privproto.ListDirResult{Entries: entries}, err
	case privproto.OpMkdirAs:
		return map[string]bool{"created": true}, mkdirBeneath(homeFD, req.Path, req.Mode)
	case privproto.OpRemoveAs:
		return map[string]bool{"removed": true}, removeBeneath(homeFD, req.Path, req.Recursive)
	case privproto.OpCopyFileAs:
		source := os.NewFile(workerSourceFD, "source")
		defer source.Close()
		return map[string]bool{"copied": true}, copyIntoBeneath(homeFD, req.Dst, source, req.Mode)
	case privproto.OpExtractZipAs:
		reader, err := workerZipReader(req)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"extracted": true}, extractZipBeneath(homeFD, req.Dst, reader)
	case privproto.OpCloneAs:
		return nil, execClone(homeFD, req)
	default:
		return nil, fmt.Errorf("%w: worker op %q", privproto.ErrRejected, req.Op)
	}
}

func workerZipReader(req workerRequest) (*zip.Reader, error) {
	if !req.SourceFD {
		data, err := base64.StdEncoding.DecodeString(req.ZipBase64)
		if err != nil {
			return nil, err
		}
		return zip.NewReader(bytes.NewReader(data), int64(len(data)))
	}
	source := os.NewFile(workerSourceFD, "source")
	info, err := source.Stat()
	if err != nil {
		return nil, err
	}
	return zip.NewReader(source, info.Size())
}

// execClone replaces the worker with git, its cwd pinned (fchdir) to the
// destination's parent opened without symlinks; see cloneCommand for the
// fixed git invocation.
func execClone(homeFD int, req workerRequest) error {
	parentFD, base, err := openParent(homeFD, req.Dst)
	if err != nil {
		return err
	}
	if err := requireAbsent(parentFD, base); err != nil {
		return err
	}
	if err := unix.Fchdir(parentFD); err != nil {
		return fmt.Errorf("enter clone parent: %w", err)
	}
	argv, env := cloneCommand(req.GitPath, req.HomesDir+"/"+req.Username, req.URL, base, true)
	return fmt.Errorf("exec git: %w", syscall.Exec(req.GitPath, argv, env))
}

// execCloneProject replaces the worker with a full-history git clone into ".",
// its cwd pinned (fchdir) to the empty project folder opened without symlinks.
func execCloneProject(req workerRequest) error {
	rootFD, err := openTrustedDir(req.RootDir)
	if err != nil {
		return err
	}
	defer unix.Close(rootFD)
	dstFD, err := openProjectCloneTarget(rootFD, req.Dst)
	if err != nil {
		return err
	}
	defer unix.Close(dstFD)
	if err := unix.Fchdir(dstFD); err != nil {
		return fmt.Errorf("enter project folder: %w", err)
	}
	argv, env := cloneCommand(req.GitPath, req.HomesDir+"/"+req.Username, req.URL, ".", false)
	return fmt.Errorf("exec git: %w", syscall.Exec(req.GitPath, argv, env))
}

// openProjectCloneTarget pins rel beneath rootFD and requires an empty directory.
func openProjectCloneTarget(rootFD int, rel string) (int, error) {
	dstFD, err := openBeneath(rootFD, rel, unix.O_PATH|unix.O_DIRECTORY)
	if err != nil {
		return -1, err
	}
	names, err := readDirNames(dstFD)
	if err == nil && len(names) > 0 {
		err = fmt.Errorf("%w: project folder %q is not empty", privproto.ErrRejected, rel)
	}
	if err != nil {
		unix.Close(dstFD)
		return -1, err
	}
	return dstFD, nil
}
