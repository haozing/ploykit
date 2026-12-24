// Package storagex HTTP companions (storage-walk #14): the serving handler
// for the /uploads/ URL convention LocalBackend.URL() produces, and the
// multipart parsing helper for upload endpoints. Both are opt-in building
// blocks — authentication and upload policy (who may store what, size/type
// ceilings per route) remain product decisions and live in the product's own
// handler wrapping these.
package storagex

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// ServeUploads serves previously stored objects under the URL space the
// backend's URL() produces ("/uploads/{key}" for Local). GET/HEAD only;
// Content-Type from the stored metadata; immutable caching (objects are
// content-addressed by key convention — products that overwrite keys in
// place should lower the max-age); Content-Disposition inherits the
// safe-default (inline for non-scriptable types, attachment otherwise) the
// store already decided at Put time. Range requests are not implemented —
// media streaming products should front this with their own handler.
func ServeUploads(store Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/uploads/")
		if !ValidKey(key) {
			http.NotFound(w, r)
			return
		}
		body, obj, err := store.Open(r.Context(), key)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		defer body.Close()

		ct := obj.ContentType
		if ct == "" {
			ct = mime.TypeByExtension(path.Ext(key))
		}
		if ct == "" {
			ct = "application/octet-stream"
		}
		w.Header().Set("Content-Type", ct)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if disp := dispositionFor(ct); disp == "attachment" {
			w.Header().Set("Content-Disposition", "attachment")
		}
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = io.Copy(w, body)
	})
}

// Uploaded is one parsed multipart file part.
type Uploaded struct {
	Filename    string
	ContentType string
	Data        []byte
}

// ErrUploadTooLarge wraps the MaxBytesReader breach so products can map it
// to 413 without string matching.
var ErrUploadTooLarge = errors.New("storagex: upload exceeds the configured limit")

const (
	// maxUploadFormFieldBytes bounds one non-file multipart form field (e.g.
	// project_id). Fields are buffered in memory, so an oversized one is
	// rejected instead of parsed.
	maxUploadFormFieldBytes = 64 << 10
	maxUploadFormFields     = 32
	// uploadMultipartOverhead is the extra byte budget granted on top of the
	// file cap for multipart boundaries, part headers and small form fields.
	uploadMultipartOverhead = 1 << 20
)

// ParseUpload reads exactly one file part from a multipart request body
// ("file" by field name; use ParseUploadField for another name).
//
// Parsing is streaming (mime/multipart.Reader): the file part is read through
// an io.LimitReader at maxBytes+1 and the raw body is capped internally at
// maxBytes+uploadMultipartOverhead, so oversized bodies are rejected without
// being buffered to memory or spilling to the OS temp directory. Callers may
// still wrap r.Body in http.MaxBytesReader, but correctness does not depend on
// it — an exempted route with no transport cap remains bounded here.
// ErrUploadTooLarge signals the size cap; malformed multipart input and missing
// file parts return ordinary errors (map them to 400).
func ParseUpload(r *http.Request, maxBytes int64) (Uploaded, error) {
	return ParseUploadField(r, maxBytes, "file")
}

// ParseUploadField is ParseUpload with an explicit form field name.
func ParseUploadField(r *http.Request, maxBytes int64, field string) (Uploaded, error) {
	if r.Body == nil {
		return Uploaded{}, http.ErrMissingFile
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	capR := &capBodyReader{r: r.Body, remaining: maxBytes + uploadMultipartOverhead}
	origBody := r.Body
	r.Body = struct {
		io.Reader
		io.Closer
	}{capR, origBody}

	mr, err := r.MultipartReader()
	if err != nil {
		return Uploaded{}, uploadReadError(err, capR)
	}
	var (
		out     Uploaded
		gotFile bool
		form    = url.Values{}
	)
	for {
		part, perr := mr.NextPart()
		if errors.Is(perr, io.EOF) {
			break
		}
		if perr != nil {
			return Uploaded{}, uploadReadError(perr, capR)
		}
		name := part.FormName()
		if name == "" {
			part.Close()
			return Uploaded{}, errors.New("storagex: multipart part has no form name")
		}
		filename := part.FileName()
		if name == field && filename != "" {
			if gotFile {
				part.Close()
				return Uploaded{}, fmt.Errorf("storagex: multipart part %q appears more than once", field)
			}
			ct := part.Header.Get("Content-Type")
			data, rerr := io.ReadAll(io.LimitReader(part, maxBytes+1))
			part.Close()
			if rerr != nil {
				return Uploaded{}, uploadReadError(rerr, capR)
			}
			if int64(len(data)) > maxBytes {
				return Uploaded{}, ErrUploadTooLarge
			}
			if ct == "" {
				ct = mime.TypeByExtension(path.Ext(filename))
			}
			out = Uploaded{Filename: filename, ContentType: ct, Data: data}
			gotFile = true
			continue
		}
		if filename != "" {
			part.Close()
			return Uploaded{}, fmt.Errorf("storagex: unexpected file part %q", name)
		}
		if len(form) >= maxUploadFormFields {
			part.Close()
			return Uploaded{}, errors.New("storagex: too many multipart form fields")
		}
		val, rerr := io.ReadAll(io.LimitReader(part, maxUploadFormFieldBytes+1))
		part.Close()
		if rerr != nil {
			return Uploaded{}, uploadReadError(rerr, capR)
		}
		if len(val) > maxUploadFormFieldBytes {
			return Uploaded{}, ErrUploadTooLarge
		}
		form.Add(name, string(val))
	}
	if !gotFile {
		return Uploaded{}, http.ErrMissingFile
	}
	// Keep non-file fields reachable through r.FormValue: handlers read
	// fields such as project_id after parsing, and they may appear after the
	// file part in the multipart stream.
	if r.Form == nil {
		_ = r.ParseForm()
		if r.Form == nil {
			r.Form = url.Values{}
		}
	}
	for k, vs := range form {
		r.Form[k] = append(r.Form[k], vs...)
	}
	r.PostForm = form
	return out, nil
}

// capBodyReader enforces a hard total byte ceiling on the raw multipart stream
// independent of any outer http.MaxBytesReader.
type capBodyReader struct {
	r         io.Reader
	remaining int64
	exceeded  bool
}

func (c *capBodyReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	maxRead := c.remaining + 1
	if int64(len(p)) > maxRead {
		p = p[:maxRead]
	}
	n, err := c.r.Read(p)
	if int64(n) > c.remaining {
		c.exceeded = true
		return 0, ErrUploadTooLarge
	}
	c.remaining -= int64(n)
	return n, err
}

func uploadReadError(err error, capR *capBodyReader) error {
	if capR != nil && capR.exceeded {
		return ErrUploadTooLarge
	}
	if errors.Is(err, ErrUploadTooLarge) {
		return ErrUploadTooLarge
	}
	var maxErr *http.MaxBytesError
	if errors.As(err, &maxErr) {
		return ErrUploadTooLarge
	}
	if errors.Is(err, multipart.ErrMessageTooLarge) {
		return ErrUploadTooLarge
	}
	return err
}
