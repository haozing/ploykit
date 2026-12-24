package storagex

import (
	"net/http"
	"net/url"
	"sort"

	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type LocalBackend struct {
	Root string

	rootOnce sync.Once
	rootReal string
	rootErr  error

	// putLocks serializes writes that target the same key (striped, so
	// unrelated keys still write in parallel). Same-key writes carry the same
	// bytes for content-addressed objects; letting the first one land and the
	// rest recognize "already there" avoids redundant replaces, which a
	// concurrent reader cannot tolerate on Windows (see renameReplacing).
	putLocks [putLockStripes]sync.Mutex
}

// putLockStripes is the width of the per-key write lock stripe table.
const putLockStripes = 64

// putLock returns the stripe that serializes writes of one key.
func (l *LocalBackend) putLock(key string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return &l.putLocks[h.Sum32()%putLockStripes]
}

func NewLocal(root string) (*LocalBackend, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	return &LocalBackend{Root: root}, nil
}

type meta struct {
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Disposition string `json:"disposition"`
	Filename    string `json:"filename,omitempty"`
}

func (l *LocalBackend) realRoot() (string, error) {
	l.rootOnce.Do(func() {
		real, err := filepath.EvalSymlinks(l.Root)
		if err != nil {
			l.rootErr = err
			return
		}
		l.rootReal, l.rootErr = filepath.Abs(real)
	})
	return l.rootReal, l.rootErr
}

func resolveExisting(p string) string {
	cur, tail := p, ""
	for {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			if tail == "" {
				return real
			}
			return filepath.Join(real, tail)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

func (l *LocalBackend) path(key string) (string, error) {
	if !ValidKey(key) {
		return "", errors.New("storagex: invalid key")
	}
	p := filepath.Join(l.Root, filepath.FromSlash(key))

	rootAbs, err := filepath.Abs(l.Root)
	if err != nil {
		return "", err
	}
	pAbs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}

	if pAbs != rootAbs && !strings.HasPrefix(pAbs, rootAbs+string(os.PathSeparator)) {
		return "", errors.New("storagex: path escape rejected")
	}

	rootReal, err := l.realRoot()
	if err != nil {
		return "", err
	}
	resolved := resolveExisting(pAbs)
	if resolved != rootReal && !strings.HasPrefix(resolved, rootReal+string(os.PathSeparator)) {
		return "", errors.New("storagex: path escape rejected")
	}
	return pAbs, nil
}

func (l *LocalBackend) metaPath(key string) (string, error) {
	p, err := l.path(key)
	if err != nil {
		return "", err
	}
	return p + ".meta.json", nil
}

func (l *LocalBackend) Put(_ context.Context, key, contentType string, r io.Reader) (Object, error) {
	lock := l.putLock(key)
	lock.Lock()
	defer lock.Unlock()

	p, err := l.path(key)
	if err != nil {
		return Object{}, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return Object{}, err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".upload-*")
	if err != nil {
		return Object{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		tmp.Close()
		return Object{}, err
	}
	if err := tmp.Close(); err != nil {
		return Object{}, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := renameReplacing(tmpName, p, sum); err != nil {
		return Object{}, err
	}
	m := meta{ContentType: contentType, Size: size, SHA256: sum,
		Disposition: dispositionFor(contentType), Filename: filepath.Base(key)}
	mb, _ := json.Marshal(m)

	if err := writeFileAtomic(p+".meta.json", mb, 0o644); err != nil {
		return Object{}, err
	}
	return Object{Key: key, ContentType: contentType, Size: size, SHA256: m.SHA256}, nil
}

func writeFileAtomic(p string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), ".meta-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	return renameReplacing(name, p, hex.EncodeToString(sum[:]))
}

func (l *LocalBackend) Open(_ context.Context, key string) (io.ReadCloser, Object, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, Object{}, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, Object{}, err
	}
	obj, err := l.objectFor(key, p, f)
	if err != nil {
		f.Close()
		return nil, Object{}, err
	}
	return f, obj, nil
}

// objectFor loads an object's Put-time metadata sidecar. Files written outside
// Put (migration tools, rsync, manual copies) have no sidecar; failing those
// closed made "file present but served 404, zero logs" a multi-hour incident
// (field report: 12 blog images). A missing sidecar falls back to stat +
// content sniffing and says so; a CORRUPT sidecar stays a hard error — that is
// real metadata damage, not an absence.
func (l *LocalBackend) objectFor(key, p string, f *os.File) (Object, error) {
	mb, err := os.ReadFile(p + ".meta.json")
	if errors.Is(err, os.ErrNotExist) {
		return sniffObject(key, f)
	}
	if err != nil {
		return Object{}, err
	}
	var m meta
	if err := json.Unmarshal(mb, &m); err != nil {
		return Object{}, err
	}
	return Object{Key: key, ContentType: m.ContentType, Size: m.Size, SHA256: m.SHA256}, nil
}

func sniffObject(key string, f *os.File) (Object, error) {
	st, err := f.Stat()
	if err != nil {
		return Object{}, err
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	ct := http.DetectContentType(head[:n])
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return Object{}, err
	}
	slog.Warn("storagex: meta sidecar missing, serving with sniffed content type (object was written outside Put)", "key", key, "content_type", ct)
	return Object{Key: key, ContentType: ct, Size: st.Size()}, nil
}

func (l *LocalBackend) Delete(_ context.Context, key string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}

	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(p + ".meta.json"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (l *LocalBackend) DeleteMulti(ctx context.Context, keys ...string) error {
	return deleteMulti(ctx, keys, l.Delete)
}

func (l *LocalBackend) URL(key string) string { return "/uploads/" + escapeKey(key) }

func (l *LocalBackend) Presign(_ context.Context, key string, _ time.Duration) (string, error) {
	return l.URL(key), nil
}

func (l *LocalBackend) LoadMeta(key string) (meta, error) {
	mp, err := l.metaPath(key)
	if err != nil {
		return meta{}, err
	}
	mb, err := os.ReadFile(mp)
	if err != nil {
		return meta{}, err
	}
	var m meta
	return m, json.Unmarshal(mb, &m)
}

// List walks the on-disk tree under the escaped prefix and materializes
// Objects from the sidecar .meta.json files (storage-walk #10). Objects whose
// sidecar is missing or unreadable are skipped rather than failing the walk —
// a half-written or externally tampered file must not break quota accounting
// for everything else.
func (l *LocalBackend) List(ctx context.Context, prefix string) ([]Object, error) {
	root, err := l.realRoot()
	if err != nil {
		return nil, err
	}
	escaped := escapeKey(prefix)
	start := filepath.Join(root, filepath.FromSlash(escaped))
	out := []Object{}
	walkErr := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(p, ".meta.json") {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		key := strings.TrimSuffix(filepath.ToSlash(rel), ".meta.json")
		if escaped != "" && !strings.HasPrefix(key, escaped) {
			return nil
		}
		// key is escaped on disk; surface the unescaped form
		if unescaped, uerr := url.PathUnescape(strings.ReplaceAll(key, "%2F", "%252F")); uerr == nil {
			key = unescaped
		}
		mb, merr := os.ReadFile(p)
		if merr != nil {
			return nil // skip unreadable sidecars (see doc comment)
		}
		var m meta
		if jerr := json.Unmarshal(mb, &m); jerr != nil {
			return nil
		}
		out = append(out, Object{Key: key, ContentType: m.ContentType, Size: m.Size, SHA256: m.SHA256})
		return nil
	})
	if walkErr != nil {
		// A start path that doesn't exist yet (fresh prefix) is an empty
		// listing, not an error.
		if os.IsNotExist(walkErr) || (start != root && walkErr != nil && os.IsNotExist(walkErr)) {
			return out, nil
		}
		return nil, walkErr
	}
	_ = ctx
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}
