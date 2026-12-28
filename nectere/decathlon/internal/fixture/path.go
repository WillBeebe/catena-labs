package fixture

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/WillBeebe/catena-labs/nectere/decathlon/internal/wire"
)

// ValidateRelPath rejects empty paths, NUL bytes, backslashes, external URIs,
// absolute paths, and any traversal segments ("." or "..").
func ValidateRelPath(rel string) error {
	if rel == "" {
		return fmt.Errorf("%w: empty relative path", ErrExternalPath)
	}
	if strings.ContainsRune(rel, '\x00') {
		return fmt.Errorf("%w: NUL byte in path", ErrPathTraversal)
	}
	if strings.ContainsRune(rel, '\\') {
		return fmt.Errorf("%w: backslash forbidden in path %q", ErrPathTraversal, rel)
	}
	if hasExternalURIScheme(rel) {
		return fmt.Errorf("%w: URI scheme forbidden in path %q", ErrExternalPath, rel)
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return fmt.Errorf("%w: absolute path %q forbidden", ErrExternalPath, rel)
	}
	parts := strings.Split(rel, "/")
	for _, part := range parts {
		if part == "" || part == "." {
			return fmt.Errorf("%w: non-canonical segment %q in path %q", ErrPathTraversal, part, rel)
		}
		if part == ".." {
			return fmt.Errorf("%w: traversal segment in path %q", ErrPathTraversal, rel)
		}
	}
	return nil
}

func hasExternalURIScheme(p string) bool {
	lower := strings.ToLower(p)
	if strings.Contains(lower, "://") {
		return true
	}
	if strings.HasPrefix(lower, "file:") || strings.HasPrefix(lower, "http:") || strings.HasPrefix(lower, "https:") {
		return true
	}
	return false
}

func hasRawTraversal(p string) bool {
	if strings.ContainsRune(p, '\x00') || strings.ContainsRune(p, '\\') {
		return true
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// ValidateRootPath validates a root directory path, rejecting empty strings,
// external URIs, raw traversal segments, and symlinks at the target or along
// any existing ancestor path.
func ValidateRootPath(p string) (string, error) {
	if p == "" {
		return "", fmt.Errorf("%w: empty root path", ErrExternalPath)
	}
	if hasExternalURIScheme(p) {
		return "", fmt.Errorf("%w: URI scheme forbidden in root path %q", ErrExternalPath, p)
	}
	if hasRawTraversal(p) {
		return "", fmt.Errorf("%w: traversal or invalid separator in root path %q", ErrPathTraversal, p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("%w: abs %q: %v", ErrExternalPath, p, err)
	}
	abs = filepath.Clean(abs)

	// Walk upward until we locate the deepest existing path component and ensure
	// neither that component nor any ancestor is a symlink.
	cur := abs
	for {
		info, lerr := os.Lstat(cur)
		if lerr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("%w: %q is a symlink", ErrSymlinkPath, cur)
			}
			if !info.IsDir() {
				return "", fmt.Errorf("%w: %q exists and is not a directory", ErrExternalPath, cur)
			}
			resolved, rerr := filepath.EvalSymlinks(cur)
			if rerr != nil {
				return "", fmt.Errorf("%w: resolve %q: %v", ErrSymlinkPath, cur, rerr)
			}
			if filepath.Clean(resolved) != filepath.Clean(cur) {
				return "", fmt.Errorf("%w: ancestor symlink detected along %q (resolved %q)", ErrSymlinkPath, cur, resolved)
			}
			break
		}
		if !errors.Is(lerr, fs.ErrNotExist) {
			return "", fmt.Errorf("fixture: lstat %q: %w", cur, lerr)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return abs, nil
}

// ValidateDisjointRoots validates all three root paths and enforces strict
// pairwise disjointness (neither equal nor nested inside another).
func ValidateDisjointRoots(roots Roots) (Roots, error) {
	cand, err := ValidateRootPath(roots.Candidate)
	if err != nil {
		return Roots{}, fmt.Errorf("candidate root: %w", err)
	}
	grad, err := ValidateRootPath(roots.Grader)
	if err != nil {
		return Roots{}, fmt.Errorf("grader root: %w", err)
	}
	join, err := ValidateRootPath(roots.Join)
	if err != nil {
		return Roots{}, fmt.Errorf("join root: %w", err)
	}

	pairs := [][4]string{
		{"candidate", cand, "grader", grad},
		{"candidate", cand, "join", join},
		{"grader", grad, "join", join},
	}
	for _, pair := range pairs {
		if pathsOverlap(pair[1], pair[3]) {
			return Roots{}, fmt.Errorf("%w: %s (%q) overlaps %s (%q)", ErrRootOverlap, pair[0], pair[1], pair[2], pair[3])
		}
	}
	return Roots{Candidate: cand, Grader: grad, Join: join}, nil
}

func pathsOverlap(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if a == b {
		return true
	}
	if rel, err := filepath.Rel(a, b); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	if rel, err := filepath.Rel(b, a); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	return false
}

// EnsurePrivateDir validates and creates dir (and any missing child components)
// with owner-only 0700 permissions and zero symlinks. Pre-existing target
// directories with looser permissions fail closed.
func EnsurePrivateDir(dir string) error {
	abs, err := ValidateRootPath(dir)
	if err != nil {
		return err
	}
	info, lerr := os.Lstat(abs)
	if lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q is a symlink", ErrSymlinkPath, abs)
		}
		if !info.IsDir() {
			return fmt.Errorf("%w: %q is not a directory", ErrExternalPath, abs)
		}
		if info.Mode().Perm() != DirMode {
			return fmt.Errorf("%w: directory %q has mode %04o, want %04o", ErrInvalidPermissions, abs, info.Mode().Perm(), DirMode)
		}
		return nil
	}
	if !errors.Is(lerr, fs.ErrNotExist) {
		return fmt.Errorf("fixture: lstat %q: %w", abs, lerr)
	}

	// Collect missing tail segments and create each explicitly with 0700.
	var missing []string
	cur := abs
	for {
		_, err := os.Lstat(cur)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("fixture: lstat %q: %w", cur, err)
		}
		missing = append(missing, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	slices.Reverse(missing)
	for _, target := range missing {
		if err := os.Mkdir(target, DirMode); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("fixture: mkdir %q: %w", target, err)
		}
		st, err := os.Lstat(target)
		if err != nil {
			return fmt.Errorf("fixture: lstat created %q: %w", target, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q became a symlink", ErrSymlinkPath, target)
		}
		if !st.IsDir() {
			return fmt.Errorf("%w: %q is not a directory", ErrExternalPath, target)
		}
		if st.Mode().Perm() != DirMode {
			if err := os.Chmod(target, DirMode); err != nil {
				return fmt.Errorf("fixture: chmod %q: %w", target, err)
			}
		}
		st2, err := os.Lstat(target)
		if err != nil {
			return fmt.Errorf("fixture: verify %q: %w", target, err)
		}
		if st2.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q is a symlink", ErrSymlinkPath, target)
		}
		if st2.Mode().Perm() != DirMode {
			return fmt.Errorf("%w: %q mode %04o != %04o", ErrInvalidPermissions, target, st2.Mode().Perm(), DirMode)
		}
	}
	return nil
}

// openVerifiedRoot opens an existing directory as a confined *os.Root after
// verifying no symlinks exist along its path and, when requirePrivatePerm is
// true, that its permissions are exactly 0700.
func openVerifiedRoot(dir string, requirePrivatePerm bool) (*os.Root, error) {
	abs, err := ValidateRootPath(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return nil, fmt.Errorf("fixture: lstat root %q: %w", abs, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: root %q is a symlink", ErrSymlinkPath, abs)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: root %q is not a directory", ErrExternalPath, abs)
	}
	if requirePrivatePerm && info.Mode().Perm() != DirMode {
		return nil, fmt.Errorf("%w: root %q has mode %04o, want %04o", ErrInvalidPermissions, abs, info.Mode().Perm(), DirMode)
	}
	r, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("fixture: open root %q: %w", abs, err)
	}
	return r, nil
}

// ensureSubdirInRoot creates and verifies every relative directory component
// inside root with exact 0700 permissions and zero symlinks.
func ensureSubdirInRoot(root *os.Root, relDir string) error {
	if relDir == "" || relDir == "." {
		return nil
	}
	if err := ValidateRelPath(relDir); err != nil {
		return err
	}
	parts := strings.Split(relDir, "/")
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		info, err := root.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: %q inside root is a symlink", ErrSymlinkPath, cur)
			}
			if !info.IsDir() {
				return fmt.Errorf("%w: %q inside root is not a directory", ErrExternalPath, cur)
			}
			if info.Mode().Perm() != DirMode {
				return fmt.Errorf("%w: subdir %q has mode %04o, want %04o", ErrInvalidPermissions, cur, info.Mode().Perm(), DirMode)
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("fixture: lstat %q: %w", cur, err)
		}
		if err := root.Mkdir(cur, DirMode); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("fixture: mkdir %q: %w", cur, err)
		}
		st, err := root.Lstat(cur)
		if err != nil {
			return fmt.Errorf("fixture: lstat created subdir %q: %w", cur, err)
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %q is a symlink", ErrSymlinkPath, cur)
		}
		if !st.IsDir() {
			return fmt.Errorf("%w: %q is not a directory", ErrExternalPath, cur)
		}
		if st.Mode().Perm() != DirMode {
			if err := root.Chmod(cur, DirMode); err != nil {
				return fmt.Errorf("fixture: chmod subdir %q: %w", cur, err)
			}
			st, err = root.Lstat(cur)
			if err != nil {
				return fmt.Errorf("fixture: re-lstat subdir %q: %w", cur, err)
			}
			if st.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: %q is a symlink", ErrSymlinkPath, cur)
			}
			if st.Mode().Perm() != DirMode {
				return fmt.Errorf("%w: subdir %q mode %04o != %04o", ErrInvalidPermissions, cur, st.Mode().Perm(), DirMode)
			}
		}
	}
	return nil
}

// checkNoSymlinkSegmentsInRoot walks every prefix of rel inside root using
// root.Lstat and rejects any symlink component (including internal symlinks).
func checkNoSymlinkSegmentsInRoot(root *os.Root, rel string, requirePrivateDirPerm bool) (fs.FileInfo, error) {
	if err := ValidateRelPath(rel); err != nil {
		return nil, err
	}
	parts := strings.Split(rel, "/")
	cur := ""
	var lastInfo fs.FileInfo
	for i, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur = cur + "/" + part
		}
		info, err := root.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: %q inside root is a symlink", ErrSymlinkPath, cur)
		}
		if i < len(parts)-1 {
			if !info.IsDir() {
				return nil, fmt.Errorf("%w: %q is not a directory", ErrExternalPath, cur)
			}
			if requirePrivateDirPerm && info.Mode().Perm() != DirMode {
				return nil, fmt.Errorf("%w: subdir %q has mode %04o, want %04o", ErrInvalidPermissions, cur, info.Mode().Perm(), DirMode)
			}
		}
		lastInfo = info
	}
	return lastInfo, nil
}

// readFileBoundedFromRoot safely reads a regular file inside root enforcing:
// - relative path with no traversal or external scheme
// - zero symlinks along every segment (internal or external)
// - exact 0700 dir / 0600 file permissions when requirePrivatePerm is true
// - size <= maxBytes validated BEFORE allocating any buffer (and via LimitReader)
// - os.SameFile check between Lstat and opened fd Stat to defeat TOCTOU swaps.
func readFileBoundedFromRoot(root *os.Root, rel string, maxBytes int64, sizeErr error, requirePrivatePerm bool) ([]byte, error) {
	linfo, err := checkNoSymlinkSegmentsInRoot(root, rel, requirePrivatePerm)
	if err != nil {
		return nil, err
	}
	if !linfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", ErrExternalPath, rel)
	}
	if requirePrivatePerm && linfo.Mode().Perm() != FileMode {
		return nil, fmt.Errorf("%w: file %q has mode %04o, want %04o", ErrInvalidPermissions, rel, linfo.Mode().Perm(), FileMode)
	}
	if linfo.Size() < 0 || linfo.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %q size %d exceeds limit %d", sizeErr, rel, linfo.Size(), maxBytes)
	}

	f, err := root.Open(rel)
	if err != nil {
		return nil, fmt.Errorf("fixture: open %q: %w", rel, err)
	}
	defer f.Close()

	finfo, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("fixture: stat %q: %w", rel, err)
	}
	if !os.SameFile(linfo, finfo) {
		return nil, fmt.Errorf("%w: %q changed during open", ErrSymlinkPath, rel)
	}
	if !finfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", ErrExternalPath, rel)
	}
	if requirePrivatePerm && finfo.Mode().Perm() != FileMode {
		return nil, fmt.Errorf("%w: file %q has mode %04o, want %04o", ErrInvalidPermissions, rel, finfo.Mode().Perm(), FileMode)
	}
	if finfo.Size() < 0 || finfo.Size() > maxBytes {
		return nil, fmt.Errorf("%w: %q size %d exceeds limit %d", sizeErr, rel, finfo.Size(), maxBytes)
	}

	// Read with LimitReader(maxBytes+1) so a growing file cannot allocate unbounded memory.
	lr := io.LimitReader(f, maxBytes+1)
	buf := bytes.NewBuffer(make([]byte, 0, int(finfo.Size())))
	n, err := buf.ReadFrom(lr)
	if err != nil {
		return nil, fmt.Errorf("fixture: read %q: %w", rel, err)
	}
	if n > maxBytes {
		return nil, fmt.Errorf("%w: %q read %d bytes exceeds limit %d", sizeErr, rel, n, maxBytes)
	}
	return buf.Bytes(), nil
}

func randomTempSuffix() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// writeFilePrivateInRoot atomically writes data to rel inside root with 0600
// permissions. When immutable is true, an existing file with identical bytes is
// accepted idempotently while conflicting bytes fail with ErrDigestMismatch.
func writeFilePrivateInRoot(root *os.Root, rel string, data []byte, immutable bool) error {
	if err := ValidateRelPath(rel); err != nil {
		return err
	}
	dir := filepath.ToSlash(filepath.Dir(rel))
	if dir != "." {
		if err := ensureSubdirInRoot(root, dir); err != nil {
			return err
		}
	}

	// Check destination first without following symlinks.
	existingInfo, lerr := root.Lstat(rel)
	if lerr == nil {
		if existingInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: destination %q is a symlink", ErrSymlinkPath, rel)
		}
		if !existingInfo.Mode().IsRegular() {
			return fmt.Errorf("%w: destination %q is not a regular file", ErrExternalPath, rel)
		}
		if existingInfo.Mode().Perm() != FileMode {
			return fmt.Errorf("%w: destination %q has mode %04o, want %04o", ErrInvalidPermissions, rel, existingInfo.Mode().Perm(), FileMode)
		}
		if immutable {
			if existingInfo.Size() != int64(len(data)) {
				return fmt.Errorf("%w: existing blob %q size %d != %d", ErrDigestMismatch, rel, existingInfo.Size(), len(data))
			}
			existingBytes, err := readFileBoundedFromRoot(root, rel, int64(len(data)), ErrBoundsExceeded, true)
			if err != nil {
				return err
			}
			if !bytes.Equal(existingBytes, data) {
				return fmt.Errorf("%w: existing blob %q differs from incoming bytes", ErrDigestMismatch, rel)
			}
			return nil
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return fmt.Errorf("fixture: lstat %q: %w", rel, lerr)
	}

	suffix, err := randomTempSuffix()
	if err != nil {
		return fmt.Errorf("fixture: temp suffix: %w", err)
	}
	tmpRel := rel + ".tmp." + suffix
	f, err := root.OpenFile(tmpRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, FileMode)
	if err != nil {
		return fmt.Errorf("fixture: create temp %q: %w", tmpRel, err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.Close()
			_ = root.Remove(tmpRel)
		}
	}()

	if err := f.Chmod(FileMode); err != nil {
		return fmt.Errorf("fixture: fchmod %q: %w", tmpRel, err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("fixture: write %q: %w", tmpRel, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("fixture: sync %q: %w", tmpRel, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("fixture: close %q: %w", tmpRel, err)
	}

	st, err := root.Lstat(tmpRel)
	if err != nil {
		return fmt.Errorf("fixture: lstat temp %q: %w", tmpRel, err)
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: temp %q is a symlink", ErrSymlinkPath, tmpRel)
	}
	if st.Mode().Perm() != FileMode {
		return fmt.Errorf("%w: temp %q has mode %04o, want %04o", ErrInvalidPermissions, tmpRel, st.Mode().Perm(), FileMode)
	}
	if err := root.Rename(tmpRel, rel); err != nil {
		return fmt.Errorf("fixture: rename %q -> %q: %w", tmpRel, rel, err)
	}
	cleanup = false
	return nil
}

// LoadPackFile safely reads and strictly decodes a wire.Pack JSON file inside
// authorDir, rejecting symlinks, external/traversal paths, and files exceeding
// wire.MaxRecordBytes before allocation.
func LoadPackFile(authorDir string, relPath string) (wire.Pack, error) {
	root, err := openVerifiedRoot(authorDir, false)
	if err != nil {
		return wire.Pack{}, err
	}
	defer root.Close()

	raw, err := readFileBoundedFromRoot(root, relPath, wire.MaxRecordBytes, wire.ErrRecordTooLarge, false)
	if err != nil {
		return wire.Pack{}, err
	}
	var pack wire.Pack
	if err := wire.DecodeStrict(raw, &pack); err != nil {
		return wire.Pack{}, fmt.Errorf("fixture: decode pack %q: %w", relPath, err)
	}
	return pack, nil
}

// LoadAssetsFromDir safely reads declared asset files under assetDir into memory,
// validating relative paths, zero symlinks, per-asset size <= MaxExternalAssetBytes
// before allocation, asset count <= MaxAssets, and cumulative size <= MaxPackBytes.
func LoadAssetsFromDir(assetDir string, assetPaths map[string]string) (map[string][]byte, error) {
	if len(assetPaths) > wire.MaxAssets {
		return nil, fmt.Errorf("%w: asset count %d exceeds MaxAssets %d", ErrBoundsExceeded, len(assetPaths), wire.MaxAssets)
	}
	root, err := openVerifiedRoot(assetDir, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	ids := make([]string, 0, len(assetPaths))
	for id := range assetPaths {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	out := make(map[string][]byte, len(ids))
	var total int64
	for _, id := range ids {
		if err := wire.ValidateID(id); err != nil {
			return nil, fmt.Errorf("fixture: asset id %q: %w", id, err)
		}
		rel := assetPaths[id]
		data, err := readFileBoundedFromRoot(root, rel, wire.MaxExternalAssetBytes, ErrAssetTooLarge, false)
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > wire.MaxPackBytes-total {
			return nil, fmt.Errorf("%w: loaded assets exceed MaxPackBytes %d", ErrPackTooLarge, wire.MaxPackBytes)
		}
		total += int64(len(data))
		out[id] = data
	}
	return out, nil
}
