package hash

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/klauspost/compress/zstd"
	"lukechampine.com/blake3"
)

// StreamBufferSize is the fixed streaming read buffer (4 MiB).
const StreamBufferSize = 4 * 1024 * 1024

// StatIdentity captures the metadata identity used for cache hits and pre/post-read verification.
type StatIdentity struct {
	Size    int64
	MtimeNs int64
	Dev     uint64
	Inode   uint64
}

// IdentityFromFileInfo extracts StatIdentity from an os.FileInfo backed by syscall.Stat_t.
func IdentityFromFileInfo(fi os.FileInfo) (StatIdentity, error) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return StatIdentity{}, fmt.Errorf("unsupported FileInfo.Sys() type %T", fi.Sys())
	}
	return StatIdentity{
		Size:    fi.Size(),
		MtimeNs: fi.ModTime().UnixNano(),
		Dev:     uint64(st.Dev),
		Inode:   uint64(st.Ino),
	}, nil
}

// BLAKE3Bytes returns the 32-byte unkeyed BLAKE3-256 digest of data.
func BLAKE3Bytes(data []byte) [32]byte {
	return blake3.Sum256(data)
}

// BLAKE3Hex returns the lowercase 64-character hex BLAKE3-256 digest of data.
func BLAKE3Hex(data []byte) string {
	sum := blake3.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HashFileVerified streams path through BLAKE3-256 using a 4 MiB buffer and verifies
// file identity and byte count before and after reading. If the file changes mid-read,
// unstable is returned as true with err == nil.
func HashFileVerified(path string) (sum [32]byte, id StatIdentity, unstable bool, err error) {
	preFI, err := os.Lstat(path)
	if err != nil {
		return sum, id, false, err
	}
	if !preFI.Mode().IsRegular() {
		return sum, id, false, fmt.Errorf("not a regular file: %s", path)
	}
	preID, err := IdentityFromFileInfo(preFI)
	if err != nil {
		return sum, id, false, err
	}

	f, err := os.Open(path)
	if err != nil {
		return sum, id, false, err
	}
	defer f.Close()

	h := blake3.New(32, nil)
	buf := make([]byte, StreamBufferSize)
	n, err := io.CopyBuffer(h, f, buf)
	if err != nil {
		return sum, id, false, err
	}

	postFI, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return sum, preID, true, nil
		}
		return sum, id, false, err
	}
	postID, err := IdentityFromFileInfo(postFI)
	if err != nil {
		return sum, id, false, err
	}
	if n != preID.Size || preID != postID {
		return sum, postID, true, nil
	}

	copy(sum[:], h.Sum(nil))
	return sum, preID, false, nil
}

// CompressZstdAndHash compresses srcPath into a single Zstd frame (level 3 / SpeedDefault,
// no dictionary) at dstTmpPath while simultaneously computing BLAKE3-256 and SHA-256 digests
// of the compressed output bytes.
func CompressZstdAndHash(srcPath, dstTmpPath string) (rawBytes, compBytes int64, b3Hex, sha256Hex string, err error) {
	src, err := os.Open(srcPath)
	if err != nil {
		return 0, 0, "", "", fmt.Errorf("open source %q: %w", srcPath, err)
	}
	defer src.Close()

	dst, err := os.OpenFile(dstTmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, 0, "", "", fmt.Errorf("create temp zstd %q: %w", dstTmpPath, err)
	}

	b3 := blake3.New(32, nil)
	s256 := sha256.New()
	cw := &countingWriter{w: io.MultiWriter(dst, b3, s256)}

	enc, err := zstd.NewWriter(cw,
		zstd.WithEncoderLevel(zstd.SpeedDefault),
		zstd.WithEncoderConcurrency(1),
	)
	if err != nil {
		dst.Close()
		_ = os.Remove(dstTmpPath)
		return 0, 0, "", "", fmt.Errorf("create zstd encoder: %w", err)
	}

	buf := make([]byte, StreamBufferSize)
	rawBytes, copyErr := io.CopyBuffer(enc, src, buf)
	closeEncErr := enc.Close()
	syncErr := dst.Sync()
	closeDstErr := dst.Close()

	if copyErr != nil || closeEncErr != nil || syncErr != nil || closeDstErr != nil {
		_ = os.Remove(dstTmpPath)
		if copyErr != nil {
			return 0, 0, "", "", fmt.Errorf("compress copy: %w", copyErr)
		}
		if closeEncErr != nil {
			return 0, 0, "", "", fmt.Errorf("close zstd encoder: %w", closeEncErr)
		}
		if syncErr != nil {
			return 0, 0, "", "", fmt.Errorf("sync zstd file: %w", syncErr)
		}
		return 0, 0, "", "", fmt.Errorf("close zstd file: %w", closeDstErr)
	}

	return rawBytes, cw.n, hex.EncodeToString(b3.Sum(nil)), hex.EncodeToString(s256.Sum(nil)), nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}
