package main

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
)

//go:embed all:frontend
var frontendFS embed.FS

// buildAssetFiles reads the build's own asset list out of the embedded manifest
// and hands it to webx.AssetCacheManifest.
//
// This is the authoritative answer to "which URLs never change", and it is
// preferable to webx.AssetCache's filename heuristic: that heuristic cannot be
// made exact (a hand-written `Some-Page-Banner.png` looks exactly like a hash,
// while the real hash `CYhS-pAS` does not), and a false positive pins a file the
// product expects to replace in place for a year.
//
// Returns nil when the manifest is missing or unparseable; the caller then falls
// back to the heuristic. Losing the list costs cache lifetime, never
// correctness, so it must not fail the process.
func buildAssetFiles(sub fs.FS) []string {
	data, err := fs.ReadFile(sub, path.Join(".vite", "manifest.json"))
	if err != nil {
		return nil
	}
	files, err := renderx.ViteManifestFiles(data)
	if err != nil {
		return nil
	}
	return files
}

// blobCacheTTL 是本产品全部「非内容寻址、原地替换」静态资源的共享缓存期。
// 刻意用一周而非 immutable：/brand/*.png、/favicon.png、/assets/works/* 都在
// 发布时原地覆盖，长 TTL 会把回访者钉在旧字节上。（哈希资源另有
// AssetCacheManifest 给的 immutable，不受此档影响。）
const blobCacheTTL = 7 * 24 * time.Hour

// defaultCacheExts 是 webx.CachePrefixDefault 的兜底扩展名集：AssetCache 有意
// 不管的可替换静态类型。刻意不含 html（HTMLNoCache 管）、txt/xml
// （robots.txt/sitemap.xml 不能进共享缓存）。
var defaultCacheExts = []string{
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico",
	".woff", ".woff2",
}

func frontendHandler() http.Handler {
	sub, _ := fs.Sub(frontendFS, "frontend")
	// Order matters, innermost first:
	//   FileServer → AssetCache → Precompressed
	// Precompressed must sit OUTSIDE FileServer (it answers with the .br body
	// instead of letting the file server stream the identity one) but INSIDE
	// the outer gzip layer, which skips bodies that already carry a
	// Content-Encoding. AssetCache only decorates headers, so its position
	// relative to Precompressed is free — keeping it outside means a 304 keeps
	// the immutable Cache-Control it set.
	//
	// AssetCache: the asset URLs listed in the build manifest may be cached
	// forever. Without it http.FileServer sends no cache headers at all and
	// every in-site navigation re-downloads the entry chunk (measured: the same
	// 178KB file fetched twice across one /login → /register navigation).
	// Manifest paths are exact; HTML and unhashed files are absent from it and
	// pass through untouched.
	assetFiles := buildAssetFiles(sub)
	cached := webx.Precompressed(sub)(http.FileServer(http.FS(sub)))
	if len(assetFiles) > 0 {
		cached = webx.AssetCacheManifest(cached, assetFiles)
	} else {
		// No manifest (hand-assembled dist): fall back to the filename
		// heuristic and accept its documented false positives.
		cached = webx.AssetCache(cached)
	}
	// Blob asset prefixes (2026-11-11 audit P0): /templates/* and /sprites/* are
	// public images (shell.png / pack pieces / gen sprites) that vite's manifest
	// never lists (public/ files), and go:embed zeroes modtime so FileServer emits
	// no Last-Modified — measured consequence: returning visitors re-download the
	// full ~50MB every session. A 7-day shared TTL (deliberately no `immutable`:
	// these files are replaced in place at release) closes it. Longer-prefix
	// discipline is CachePrefix's; manifest files are unaffected (this layer never
	// overwrites an existing Cache-Control).
	//
	// 2026-11-13 Lighthouse batch: /brand/ and /assets/works/ had NO cache header
	// at all (measured: `None` on mark.png 358KB + both work covers) — every
	// navigation re-fetched them. Same 7-day policy; /assets/works/ is released
	// in place like the template blobs, so still no `immutable`.
	//
	// 2026-11-13 ploykit v0.28.0: the whitelist above is only as complete as this
	// product's memory — the two prefixes I forgot shipped with zero cache
	// headers and nothing logged. CachePrefixDefault is the extension-keyed
	// backstop for that class of omission; it MUST wrap outside the prefix layer
	// (godoc on both: innermost writer wins, so the default outside would claim
	// every listed extension first and these declarations would never apply).
	fileServer := webx.CachePrefixDefault(defaultCacheExts, blobCacheTTL)(
		webx.CachePrefixTTL([]string{"/templates/", "/sprites/", "/brand/", "/assets/works/"}, blobCacheTTL)(cached),
	)
	// HTMLNoCache: 壳文档（含 FileServer 直出的 HTML）一律可重验证。发版
	// 轮换 hashed chunk 后，被启发式缓存的旧壳引用已删除的资产，首次动态
	// import 直接死掉。包在这一层，mux 直挂、renderx SPA 委托、csrShell
	// 三类挂载点共享同一份策略。
	return webx.HTMLNoCache(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/api") || strings.HasPrefix(p, "/auth") ||
			strings.HasPrefix(p, "/webhook") || p == "/healthz" {
			http.NotFound(w, r)
			return
		}
		f, err := sub.Open(strings.TrimPrefix(p, "/"))
		if err == nil {
			f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}

		if strings.Contains(path.Base(p), ".") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		data, _ := fs.ReadFile(sub, "index.html")
		w.Write(data)
	}))
}
