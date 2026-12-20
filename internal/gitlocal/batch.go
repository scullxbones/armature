package gitlocal

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/scullxbones/armature/internal/ports"
)

type filesBatch struct {
	proc   Proc
	stdin  io.WriteCloser
	reader *bufio.Reader
	closed bool
}

// BeginFilesBatch starts a Git 2.25+ `cat-file --batch` session.
func (r *Repo) BeginFilesBatch() (ports.BlobBatch, error) {
	proc, err := r.run.Start("cat-file", "--batch")
	if err != nil {
		return nil, fmt.Errorf("git cat-file --batch start: %w", err)
	}
	stdin, err := proc.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("git cat-file --batch stdin: %w", err)
	}
	stdout, err := proc.StdoutPipe()
	if err != nil {
		return nil, closeStdin(stdin, fmt.Errorf("git cat-file --batch stdout: %w", err))
	}
	if err := proc.Start(); err != nil {
		return nil, closeStdin(stdin, fmt.Errorf("git cat-file --batch start: %w", err))
	}
	return &filesBatch{proc: proc, stdin: stdin, reader: bufio.NewReader(stdout)}, nil
}

func (s *filesBatch) Read(ref ports.BlobRef) (ports.BlobResult, error) {
	if s == nil || s.closed {
		return ports.BlobResult{}, fmt.Errorf("git cat-file --batch: session closed")
	}
	line := ref.Rev + ":" + ref.Path + "\n"
	if _, err := io.WriteString(s.stdin, line); err != nil {
		return ports.BlobResult{}, fmt.Errorf("git cat-file --batch write %s:%s: %w", ref.Rev, ref.Path, err)
	}
	res, err := readCatFileBatchItem(s.reader)
	if err != nil {
		return ports.BlobResult{}, fmt.Errorf("git cat-file --batch read %s:%s: %w", ref.Rev, ref.Path, err)
	}
	return res, nil
}

func (s *filesBatch) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	closeErr := s.stdin.Close()
	waitErr := s.proc.Wait()
	if waitErr != nil {
		waitErr = fmt.Errorf("git cat-file --batch: %w", waitErr)
	}
	return errors.Join(waitErr, closeErr)
}

func closeStdin(stdin io.WriteCloser, primary error) error {
	if cerr := stdin.Close(); cerr != nil {
		return errors.Join(primary, cerr)
	}
	return primary
}

func readCatFileBatchItem(r *bufio.Reader) (ports.BlobResult, error) {
	header, err := r.ReadBytes('\n')
	if err != nil {
		return ports.BlobResult{}, err
	}
	line := strings.TrimSuffix(string(header), "\n")
	if strings.HasSuffix(line, " missing") {
		return ports.BlobResult{OK: false}, nil
	}
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return ports.BlobResult{}, fmt.Errorf("bad cat-file header %q", line)
	}
	if !gitoid.Valid(fields[0]) {
		return ports.BlobResult{}, fmt.Errorf("bad cat-file oid in %q: want 40- or 64-hex object id", line)
	}
	size, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil || size < 0 {
		return ports.BlobResult{}, fmt.Errorf("bad cat-file size in %q: %w", line, err)
	}
	content := make([]byte, size)
	if _, err := io.ReadFull(r, content); err != nil {
		return ports.BlobResult{}, err
	}
	if _, err := r.ReadByte(); err != nil {
		return ports.BlobResult{}, err
	}
	return ports.BlobResult{Content: content, OK: true}, nil
}
