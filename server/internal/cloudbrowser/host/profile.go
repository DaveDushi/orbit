package host

// profile.go: a person's browser profile at rest. While the browser runs, the profile is a plain directory
// (run/<user>/profile, 0700, user orbit-browser). When it stops, the host packs it (tar + gzip, without caches,
// locks and symlinks), seals it with ChaCha20-Poly1305 (platform/secretbox) under the person's profile key and
// removes the plain directory. The key comes from Orbit with each start (ProfileKey: the app key and the user id)
// and is kept only in memory; the host cannot open a profile while its browser is stopped.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/coollabsio/orbit/server/internal/platform/secretbox"
)

// maxProfileBytes is the largest packed profile (downloads included); a bigger one is not saved (the older sealed
// copy stays) and the log says so.
const maxProfileBytes = 300 << 20

// ProfileKey is the key of a person's sealed profile: HMAC-SHA256 of the user id under the app key.
func ProfileKey(appKey *[32]byte, user string) [32]byte {
	mac := hmac.New(sha256.New, appKey[:])
	mac.Write([]byte("orbit cloud browser profile v1\x00" + user))
	var key [32]byte
	copy(key[:], mac.Sum(nil))
	return key
}

func profileAAD(user string) []byte { return []byte("orbit-cloud-browser-profile:" + user) }

// skipped are the parts of a Chromium profile that are not kept: caches (they come back), locks, crash dumps; and
// the agent's uploads (copies of Drive files, upload.go).
func skipped(rel string) bool {
	if rel == "uploads" {
		return true
	}
	base := path.Base(rel)
	switch base {
	case "Cache", "Code Cache", "GPUCache", "GrShaderCache", "ShaderCache", "GraphiteDawnCache", "DawnCache",
		"DawnGraphiteCache", "DawnWebGPUCache", "CacheStorage", "ScriptCache", "Crashpad", "BrowserMetrics",
		"Safe Browsing", "component_crx_cache", "optimization_guide_model_store", "SingletonLock",
		"SingletonSocket", "SingletonCookie", "DevToolsActivePort", "Crash Reports":
		return true
	}
	return strings.HasSuffix(base, ".tmp") || strings.HasPrefix(base, ".com.google.Chrome.")
}

// packProfile is the tar.gz of dir's regular files and folders, without the skipped parts.
func packProfile(dir string) ([]byte, error) {
	var out bytes.Buffer
	zip, _ := gzip.NewWriterLevel(&out, gzip.BestSpeed)
	archive := tar.NewWriter(zip)
	total := int64(0)
	err := filepath.WalkDir(dir, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			// a file Chromium removed meanwhile
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(dir, full)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if skipped(rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		switch {
		case info.IsDir():
			return archive.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: rel + "/", Mode: 0o700,
				ModTime: info.ModTime()})
		case info.Mode().IsRegular():
			total += info.Size()
			if total > maxProfileBytes {
				return fmt.Errorf("the profile is larger than %d MB", maxProfileBytes>>20)
			}
			file, err := os.Open(full)
			if err != nil {
				return nil
			}
			defer file.Close()
			if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: rel, Mode: 0o600,
				Size: info.Size(), ModTime: info.ModTime()}); err != nil {
				return err
			}
			_, err = io.CopyN(archive, file, info.Size())
			return err
		}
		// symlinks, sockets, devices: never
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := zip.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// unpackProfile writes a packed profile into dir (which must exist and be empty). Names that leave dir, links and
// special files are refused.
func unpackProfile(packed []byte, dir string) error {
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return err
	}
	archive := tar.NewReader(zip)
	total := int64(0)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(header.Name)
		if name == "." || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("bad name in profile: %q", header.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			total += header.Size
			if total > maxProfileBytes {
				return errors.New("the profile is too large")
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			_, err = io.CopyN(file, archive, header.Size)
			if closeErr := file.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			_ = os.Chtimes(target, header.ModTime, header.ModTime)
		default:
			return fmt.Errorf("bad entry in profile: %q", header.Name)
		}
	}
}

// sealProfile packs dir and writes the sealed copy to file (atomically).
func sealProfile(dir, file, user string, key *[32]byte) (int, error) {
	packed, err := packProfile(dir)
	if err != nil {
		return 0, err
	}
	sealed, err := secretbox.Seal(key, profileAAD(user), packed)
	if err != nil {
		return 0, err
	}
	temp := file + ".new"
	if err := os.WriteFile(temp, sealed, 0o600); err != nil {
		return 0, err
	}
	if err := os.Rename(temp, file); err != nil {
		_ = os.Remove(temp)
		return 0, err
	}
	return len(sealed), nil
}

// openProfile unseals file into dir. A missing file is an empty profile.
func openProfile(file, dir, user string, key *[32]byte) error {
	sealed, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	packed, err := secretbox.Open(key, profileAAD(user), sealed)
	if err != nil {
		return errors.New("the saved profile cannot be opened with this key")
	}
	return unpackProfile(packed, dir)
}
