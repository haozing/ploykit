#!/usr/bin/env python3
"""API contract drift guard.

Two layers of checks, all pure Python standard library:

1. Route drift: compare docs/openapi.yaml (method, path) operations with the
   Go route registrations that the example app actually mounts.
2. Schema drift: for every OpenAPI JSON request body, resolve the Go handler's
   JSON decode target (strict webx.DecodeJSON / encoding/json) and verify the
   contract's properties/required fields match it (a spec-only property would
   be rejected by DisallowUnknownFields with 400, and a pointer field marked
   required in a PATCH schema contradicts partial-update semantics).

The static scan keeps a small explicit allowlist for custom request parsers
(SCHEMA_CHECK_SKIP) so a missing decode target fails loudly instead of passing
silently.

Route scanning rules:
  - Framework domain */adapters/http/*.go (excluding _test.go)
  - platform/devx/*.go + app/*.go (composition shell routes)
  - example/cmd/app/*.go (product wiring)
  - content/http.go + content/feed.go (content domain HTTP surface)
  - billing/adapters/sim/simhttp/http.go (scanned only to apply the explicit
    dev-only /dev/billing-sim/ exclusion; unmounted from the public contract)
  - example/internal/task/*.go + example/internal/video/adapters/http/*.go
  - Go 1.22 ServeMux patterns in <recv>.Handle/HandleFunc("METHOD /path", ...).
    Comments are stripped first so commented-out routes cannot pass the guard.
    String-concatenated patterns are evaluated from string literals + package
    constants; content.MountFeeds' `col.BasePath` loop is expanded from the
    example content collection declarations. Non-method subtree mounts (e.g.
    "/metrics", `mux.Handle("/api/workspaces/{workspaceId}/", ...)`) are not
    endpoints and are skipped; an unresolvable pattern that carries an HTTP
    method literal fails loudly.
  - Sub-mux registrations (recv != "mux") are relative paths: the file's
    StripPrefix("...") literal stitches them back to absolute paths.
  - Go wildcard `{name...}` is normalized to standard template `{name}` for
    comparison; docs/openapi.yaml must still use `{name}` (checked below).

Spec side:
  - Prefer PyYAML when installed; a line scanner over this repository's
    2-space YAML subset provides identical data when PyYAML is absent
    (the CI contract job is stdlib-only).
"""

from __future__ import annotations

import json
import re
import sys
from dataclasses import dataclass, field
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SPEC = ROOT / "docs" / "openapi.yaml"
VERSIONS = ROOT / "versions.json"

HTTP_METHODS = ("get", "post", "put", "patch", "delete", "head", "options", "trace")

# Deliberately absent from docs/openapi.yaml, with explicit reasons:
#   /__renderx/         internal props-on-navigation endpoint beside the renderx catch-all
#   /dev/billing-sim/   dev-only payment simulator (PLOYKIT_DEV_BILLING_SIM; not part of the public contract)
EXCLUDED_ROUTE_PREFIXES = ("/__renderx/", "/dev/billing-sim/")
# Exact-route SEO companions outside the JSON API contract (app/renderx.go):
# crawlers fetch them like HTML pages; only the shard mount is dynamic.
EXCLUDED_EXACT_ROUTES = {("GET", "/robots.txt"), ("GET", "/sitemap.xml")}

# JSON request bodies whose parser is not a single Go decode struct.
SCHEMA_CHECK_SKIP = {
    ("POST", "/api/content/{collection}/ingest"): (
        "content ingest accepts markdown/JSON via ParseIngest (front matter + body), not one decode struct"
    ),
}

# Dynamic route expressions that are intentionally not OpenAPI endpoints, so
# the scanner must skip them explicitly instead of failing on the method
# literal (registered with file + expression + reason; keep this list tiny).
UNRESOLVED_ROUTE_EXPR_ALLOWLIST = {
    ("app/renderx.go", '"GET /"+key+".txt"'): (
        "IndexNow ownership verification file (env-keyed filename, not an API endpoint)"
    ),
    ("app/renderx.go", '"GET "+sitemapOpts.ShardPathPrefix+"/"'): (
        "sitemap shard subtree mount (non-OpenAPI SEO companion; /sitemap.xml is also outside the API contract)"
    ),
}

SCAN_FILES = [
    *sorted(ROOT.glob("*/adapters/http/*.go")),
    *sorted(ROOT.glob("platform/devx/*.go")),
    *sorted(ROOT.glob("app/*.go")),
    *sorted(ROOT.glob("example/cmd/app/*.go")),
    ROOT / "content" / "http.go",
    ROOT / "content" / "feed.go",
    ROOT / "billing" / "adapters" / "sim" / "simhttp" / "http.go",
    *sorted((ROOT / "example" / "internal").glob("task/*.go")),
    *sorted((ROOT / "example" / "internal" / "video" / "adapters" / "http").glob("*.go")),
]

BASE_PATH_MARKER = "__COLLECTION_BASE_PATH__"


# ---------------------------------------------------------------------------
# Spec model
# ---------------------------------------------------------------------------


@dataclass
class RequestSchema:
    name: str
    properties: list[str]
    required: list[str]
    inline: bool = False


@dataclass
class SpecModel:
    routes: set[tuple[str, str]] = field(default_factory=set)
    requests: dict[tuple[str, str], RequestSchema] = field(default_factory=dict)
    path_param_issues: list[str] = field(default_factory=list)
    info_version: str = ""


def _template_vars(path: str) -> list[str]:
    return re.findall(r"\{([^{}]+)\}", path)


def _validate_path_params(model: SpecModel, path: str, declared: set[str]) -> None:
    vars_ = _template_vars(path)
    if any("..." in v or not re.fullmatch(r"[A-Za-z_]\w*", v) for v in vars_):
        model.path_param_issues.append(
            f"path template {path} uses a non-standard variable name {vars_} (use {{name}}, not {{name...}})"
        )
    var_set = set(vars_)
    for v in sorted(var_set - declared):
        model.path_param_issues.append(
            f"path template {path} declares {{{v}}} but no in:path parameter with name {v!r} exists"
        )
    for d in sorted(declared - var_set):
        model.path_param_issues.append(
            f"path {path} declares in:path parameter {d!r} that is not present in the template"
        )


def _schema_from_doc(doc: dict, schema: object) -> RequestSchema:
    if not isinstance(schema, dict):
        return RequestSchema(name="<invalid>", properties=[], required=[])
    if "$ref" in schema:
        name = str(schema["$ref"]).split("/")[-1]
        target = ((doc.get("components") or {}).get("schemas") or {}).get(name)
        if not isinstance(target, dict):
            return RequestSchema(name=name, properties=[], required=[])
        props = list((target.get("properties") or {}).keys())
        return RequestSchema(name=name, properties=props, required=list(target.get("required") or []))
    props = list((schema.get("properties") or {}).keys())
    return RequestSchema(
        name="<inline>", properties=props, required=list(schema.get("required") or []), inline=True
    )


def _spec_model_yaml(text: str) -> SpecModel:
    import yaml  # type: ignore

    doc = yaml.safe_load(text)
    model = SpecModel()
    model.info_version = str((doc.get("info") or {}).get("version") or "")
    components = doc.get("components") or {}
    comp_params = components.get("parameters") or {}
    paths = doc.get("paths") or {}
    for path, item in paths.items():
        if not isinstance(item, dict):
            continue
        model.routes.update({(m.upper(), path) for m in HTTP_METHODS if m in item})
        path_level = list(item.get("parameters") or [])
        declared: set[str] = set()
        for p in path_level:
            if not isinstance(p, dict):
                continue
            if "$ref" in p:
                p = comp_params.get(str(p["$ref"]).split("/")[-1], {})
            if isinstance(p, dict) and p.get("in") == "path" and p.get("name"):
                declared.add(str(p["name"]))
        for method in HTTP_METHODS:
            op = item.get(method)
            if not isinstance(op, dict):
                continue
            op_declared = set(declared)
            for p in op.get("parameters") or []:
                if not isinstance(p, dict):
                    continue
                if "$ref" in p:
                    p = comp_params.get(str(p["$ref"]).split("/")[-1], {})
                if isinstance(p, dict) and p.get("in") == "path" and p.get("name"):
                    op_declared.add(str(p["name"]))
            _validate_path_params(model, path, op_declared)
            rb = op.get("requestBody")
            if not isinstance(rb, dict):
                continue
            content = rb.get("content") or {}
            media = content.get("application/json")
            if not isinstance(media, dict):
                continue
            model.requests[(method.upper(), path)] = _schema_from_doc(doc, media.get("schema"))
    return model


# --- stdlib fallback scanner (2-space YAML subset used by docs/openapi.yaml) --


def _indent(line: str) -> int:
    return len(line) - len(line.lstrip(" "))


def _clean_lines(text: str) -> list[str]:
    out = []
    for line in text.splitlines():
        if line.lstrip().startswith("#"):
            out.append("")
        else:
            out.append(line.rstrip())
    return out


def _parse_flow_list(value: str) -> list[str]:
    m = re.search(r"\[(.*)\]", value)
    if not m:
        return []
    inner = m.group(1)
    items: list[str] = []
    cur: list[str] = []
    quote: str | None = None
    for ch in inner:
        if quote:
            cur.append(ch)
            if ch == quote:
                quote = None
        elif ch in "\"'":
            quote = ch
            cur.append(ch)
        elif ch == ",":
            items.append("".join(cur).strip())
            cur = []
        else:
            cur.append(ch)
    if "".join(cur).strip():
        items.append("".join(cur).strip())
    out = []
    for it in items:
        if len(it) >= 2 and it[0] == it[-1] and it[0] in "\"'":
            it = it[1:-1]
        if it:
            out.append(it)
    return out


def _unquote(value: str) -> str:
    value = value.strip()
    if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
        return value[1:-1]
    return value


def _block_end(lines: list[str], start: int) -> int:
    """Index just past the block that starts at `start` (indent > header indent)."""
    base = _indent(lines[start])
    i = start + 1
    while i < len(lines):
        line = lines[i]
        if not line.strip():
            i += 1
            continue
        if _indent(line) <= base:
            break
        i += 1
    return i


def _find_header(lines: list[str], start: int, end: int, indent: int, key: str) -> int | None:
    pattern = re.compile(r"^\s{%d}%s:\s*$" % (indent, re.escape(key)))
    for i in range(start, end):
        if pattern.match(lines[i]):
            return i
    return None


def _parse_params_block(lines: list[str], start: int, end: int, comp_params: dict[str, tuple[str, str]]) -> set[str]:
    names: set[str] = set()
    items: list[list[str]] = []
    cur: list[str] = []
    item_indent: int | None = None
    for line in lines[start:end]:
        if not line.strip():
            continue
        stripped = line.lstrip(" ")
        ind = _indent(line)
        if stripped.startswith("- "):
            if cur and (item_indent is None or ind <= item_indent):
                items.append(cur)
                cur = []
            if item_indent is None or ind < item_indent:
                item_indent = ind
            cur.append(stripped[2:])
        elif cur is not None:
            cur.append(stripped)
    if cur:
        items.append(cur)
    for item_lines in items:
        text = " ".join(item_lines)
        ref = re.search(r"#/components/parameters/([A-Za-z0-9_]+)", text)
        if ref:
            info = comp_params.get(ref.group(1))
            if info and info[1] == "path":
                names.add(info[0])
            elif info is None:
                names.add(ref.group(1))
            continue
        m_in = re.search(r"(?:^|[\s{,])in:\s*([A-Za-z_]+)", text)
        m_name = re.search(r"(?:^|[\s{,])name:\s*([A-Za-z0-9_.-]+)", text)
        if m_name and m_in and m_in.group(1) == "path":
            names.add(_unquote(m_name.group(1)))
    return names


def _spec_model_fallback(text: str) -> SpecModel:
    lines = _clean_lines(text)
    model = SpecModel()

    # info.version
    for i, line in enumerate(lines):
        if line == "info:":
            end = _block_end(lines, i)
            for j in range(i + 1, end):
                m = re.match(r"^\s{2}version:\s*(.+)$", lines[j])
                if m:
                    model.info_version = _unquote(m.group(1))
            break

    # components.parameters / components.schemas
    comp_params: dict[str, tuple[str, str]] = {}
    schemas: dict[str, tuple[list[str], list[str]]] = {}
    comp_start = next((i for i, l in enumerate(lines) if l == "components:"), None)
    if comp_start is not None:
        comp_end = _block_end(lines, comp_start)
        params_hdr = _find_header(lines, comp_start + 1, comp_end, 2, "parameters")
        if params_hdr is not None:
            p_end = _block_end(lines, params_hdr)
            i = params_hdr + 1
            while i < p_end:
                m = re.match(r"^    ([A-Za-z0-9_]+):\s*$", lines[i])
                if m:
                    k_end = _block_end(lines, i)
                    name = ""
                    where = ""
                    for line in lines[i + 1 : k_end]:
                        nm = re.match(r"^\s+name:\s*(.+)$", line)
                        if nm:
                            name = _unquote(nm.group(1))
                        im = re.match(r"^\s+in:\s*([A-Za-z_]+)\s*$", line)
                        if im:
                            where = im.group(1)
                    comp_params[m.group(1)] = (name, where)
                    i = k_end
                else:
                    i += 1
        schemas_hdr = _find_header(lines, comp_start + 1, comp_end, 2, "schemas")
        if schemas_hdr is not None:
            s_end = _block_end(lines, schemas_hdr)
            i = schemas_hdr + 1
            while i < s_end:
                m = re.match(r"^    ([A-Za-z0-9_]+):\s*$", lines[i])
                if m:
                    name = m.group(1)
                    k_end = _block_end(lines, i)
                    props_hdr = _find_header(lines, i + 1, k_end, 6, "properties")
                    required: list[str] = []
                    props: list[str] = []
                    for j in range(i + 1, k_end):
                        if _indent(lines[j]) == 6 and lines[j].strip().startswith("required:"):
                            required = _parse_flow_list(lines[j])
                    if props_hdr is not None:
                        paren_end = _block_end(lines, props_hdr)
                        for j in range(props_hdr + 1, paren_end):
                            if _indent(lines[j]) == 8:
                                pm = re.match(r"^        ([A-Za-z0-9_$-]+):", lines[j])
                                if pm:
                                    props.append(pm.group(1))
                    schemas[name] = (props, required)
                    i = k_end
                else:
                    i += 1

    def schema_for(node_lines: list[str]) -> RequestSchema:
        ref = re.search(r"#/components/schemas/([A-Za-z0-9_]+)", " ".join(l.strip() for l in node_lines[:4]))
        if ref:
            name = ref.group(1)
            props, required = schemas.get(name, ([], []))
            return RequestSchema(name=name, properties=props, required=required)
        props: list[str] = []
        required: list[str] = []
        # node_lines starts at the line after `schema:`; detect the detail indent
        detail_indent = None
        props_header_idx = None
        props_header_indent = None
        for idx, line in enumerate(node_lines):
            if not line.strip():
                continue
            ind = _indent(line)
            if detail_indent is None:
                detail_indent = ind
            if ind == detail_indent and line.strip().startswith("required:"):
                required = _parse_flow_list(line)
            if ind == detail_indent and line.strip() == "properties:":
                props_header_idx = idx
                props_header_indent = ind
        if props_header_idx is not None and props_header_indent is not None:
            for line in node_lines[props_header_idx + 1 :]:
                if not line.strip():
                    continue
                ind = _indent(line)
                if ind <= props_header_indent:
                    break
                if ind == props_header_indent + 2:
                    pm = re.match(r"\s*([A-Za-z0-9_$-]+):", line)
                    if pm:
                        props.append(pm.group(1))
        return RequestSchema(name="<inline>", properties=props, required=required, inline=True)

    # paths
    paths_idx = next((i for i, l in enumerate(lines) if l == "paths:"), None)
    if paths_idx is None:
        return model
    i = paths_idx + 1
    while i < len(lines):
        line = lines[i]
        if line and _indent(line) == 0:
            break
        m = re.match(r"^  (/[^:]+):\s*$", line)
        if not m:
            i += 1
            continue
        path = m.group(1)
        p_end = _block_end(lines, i)
        # path-level parameters
        path_params: set[str] = set()
        ph = _find_header(lines, i + 1, p_end, 4, "parameters")
        if ph is not None:
            ph_end = _block_end(lines, ph)
            path_params |= _parse_params_block(lines, ph + 1, ph_end, comp_params)
        j = i + 1
        while j < p_end:
            mm = re.match(r"^    (get|post|put|patch|delete|head|options|trace):\s*$", lines[j])
            if not mm:
                j += 1
                continue
            method = mm.group(1).upper()
            op_end = _block_end(lines, j)
            model.routes.add((method, path))
            declared = set(path_params)
            oph = _find_header(lines, j + 1, op_end, 6, "parameters")
            if oph is not None:
                oph_end = _block_end(lines, oph)
                declared |= _parse_params_block(lines, oph + 1, oph_end, comp_params)
            _validate_path_params(model, path, declared)
            rb = _find_header(lines, j + 1, op_end, 6, "requestBody")
            if rb is not None:
                rb_end = _block_end(lines, rb)
                content = _find_header(lines, rb + 1, rb_end, 8, "content")
                if content is not None:
                    c_end = _block_end(lines, content)
                    # media type key can appear at indent 10
                    for k in range(content + 1, c_end):
                        if re.match(r"^\s{10}application/json:\s*$", lines[k]):
                            m_end = _block_end(lines, k)
                            sh = _find_header(lines, k + 1, m_end, 12, "schema")
                            if sh is not None:
                                sh_end = _block_end(lines, sh)
                                node = lines[sh:sh_end]
                                model.requests[(method, path)] = schema_for(node[1:])
                            break
            j = op_end
        i = p_end
    return model


def spec_model(text: str) -> tuple[SpecModel, str]:
    """Return (model, backend) where backend is 'pyyaml' or 'stdlib'."""
    try:
        return _spec_model_yaml(text), "pyyaml"
    except ImportError:
        return _spec_model_fallback(text), "stdlib"


# ---------------------------------------------------------------------------
# Go source scanning
# ---------------------------------------------------------------------------


def strip_go_comments(src: str) -> str:
    """Blank out // and /* */ comments while preserving string literals."""
    out: list[str] = []
    i = 0
    n = len(src)
    state = "code"
    while i < n:
        c = src[i]
        if state == "code":
            if c == "/" and i + 1 < n and src[i + 1] == "/":
                state = "line"
                i += 2
                out.append("  ")
                continue
            if c == "/" and i + 1 < n and src[i + 1] == "*":
                state = "block"
                i += 2
                out.append("  ")
                continue
            if c == '"':
                state = "str"
            elif c == "`":
                state = "raw"
            elif c == "'":
                state = "rune"
            out.append(c)
            i += 1
        elif state == "line":
            if c == "\n":
                state = "code"
                out.append(c)
            else:
                out.append(" ")
            i += 1
        elif state == "block":
            if c == "*" and i + 1 < n and src[i + 1] == "/":
                state = "code"
                out.append("  ")
                i += 2
                continue
            out.append("\n" if c == "\n" else " ")
            i += 1
        elif state == "str":
            out.append(c)
            i += 1
            if c == "\\" and i < n:
                out.append(src[i])
                i += 1
            elif c == '"':
                state = "code"
        elif state == "raw":
            out.append(c)
            i += 1
            if c == "`":
                state = "code"
        elif state == "rune":
            out.append(c)
            i += 1
            if c == "\\" and i < n:
                out.append(src[i])
                i += 1
            elif c == "'":
                state = "code"
    return "".join(out)


def brace_block(src: str, open_idx: int) -> str | None:
    """Return the body inside the brace at open_idx (string-aware)."""
    if open_idx < 0 or open_idx >= len(src) or src[open_idx] != "{":
        return None
    depth = 0
    i = open_idx
    n = len(src)
    state = "code"
    while i < n:
        c = src[i]
        if state == "code":
            if c == '"':
                state = "str"
            elif c == "`":
                state = "raw"
            elif c == "'":
                state = "rune"
            elif c == "{":
                depth += 1
            elif c == "}":
                depth -= 1
                if depth == 0:
                    return src[open_idx + 1 : i]
        elif state == "str":
            if c == "\\":
                i += 1
            elif c == '"':
                state = "code"
        elif state == "raw":
            if c == "`":
                state = "code"
        elif state == "rune":
            if c == "\\":
                i += 1
            elif c == "'":
                state = "code"
        i += 1
    return None


def _parse_struct_fields(body: str) -> dict[str, tuple[str, str]]:
    """Top-level fields: json key -> (go type, go field name)."""
    fields: dict[str, tuple[str, str]] = {}
    depth = 0
    for raw_line in body.splitlines():
        line = raw_line.strip()
        if not line or line.startswith("//"):
            continue
        depth_before = depth
        # update brace depth outside strings
        in_str = False
        escaped = False
        i = 0
        while i < len(line):
            c = line[i]
            if in_str:
                if escaped:
                    escaped = False
                elif c == "\\":
                    escaped = True
                elif c == '"':
                    in_str = False
            else:
                if c == '"':
                    in_str = True
                elif c == "{":
                    depth += 1
                elif c == "}":
                    depth -= 1
            i += 1
        if depth_before != 0:
            continue
        tagm = re.search(r'`json:"([^"]*)"`', line)
        decl = line.split("`")[0].strip()
        if not decl:
            continue
        parts = decl.split(None, 1)
        if len(parts) != 2:
            continue  # embedded field or weird declaration
        name, typ = parts[0], parts[1].strip()
        if tagm:
            tag = tagm.group(1).split(",")[0]
            if tag == "-":
                continue
            key = tag or name
        else:
            key = name
        fields[key] = (typ, name)
    return fields


def _extract_imports(src: str) -> dict[str, str]:
    imps: dict[str, str] = {}
    for m in re.finditer(r"import\s*\((.*?)\)", src, re.S):
        for line in m.group(1).splitlines():
            mm = re.match(r'\s*(?:([A-Za-z_]\w*)\s+)?"([^"]+)"', line)
            if mm:
                alias = mm.group(1) or mm.group(2).split("/")[-1]
                imps[alias] = mm.group(2)
    for m in re.finditer(r'import\s+(?:([A-Za-z_]\w*)\s+)?"([^"]+)"', src):
        alias = m.group(1) or m.group(2).split("/")[-1]
        imps[alias] = m.group(2)
    return imps


def _import_dir(imp: str) -> Path | None:
    prefixes = (
        ("github.com/haozing/ploykit/", ROOT),
        ("myproduct/", ROOT / "example"),
    )
    for prefix, base in prefixes:
        if imp.startswith(prefix):
            return base / imp[len(prefix) :]
    return None


def _find_type_struct(dirpath: Path, typename: str) -> dict[str, tuple[str, str]] | None:
    if not dirpath or not dirpath.is_dir():
        return None
    for f in sorted(dirpath.glob("*.go")):
        if f.name.endswith("_test.go"):
            continue
        src = strip_go_comments(f.read_text(encoding="utf-8"))
        m = re.search(r"\btype\s+" + re.escape(typename) + r"\s+struct\s*\{", src)
        if m:
            body = brace_block(src, m.end() - 1)
            if body is not None:
                return _parse_struct_fields(body)
    return None


@dataclass
class FuncInfo:
    name: str
    file: Path
    body: str


_pkg_funcs_cache: dict[Path, dict[str, list[FuncInfo]]] = {}


def package_funcs(dirpath: Path) -> dict[str, list[FuncInfo]]:
    key = dirpath.resolve()
    if key in _pkg_funcs_cache:
        return _pkg_funcs_cache[key]
    out: dict[str, list[FuncInfo]] = {}
    if dirpath.is_dir():
        for f in sorted(dirpath.glob("*.go")):
            if f.name.endswith("_test.go"):
                continue
            src = strip_go_comments(f.read_text(encoding="utf-8"))
            for m in re.finditer(r"\bfunc\s*(?:\([^)]*\)\s*)?([A-Za-z_]\w*)\s*\(", src):
                name = m.group(1)
                # find body for this occurrence
                j = src.find("{", m.end() - 1)
                # ensure we skipped the parameter list first
                i = m.end() - 1
                depth = 0
                n = len(src)
                while i < n:
                    c = src[i]
                    if c == "(":
                        depth += 1
                    elif c == ")":
                        depth -= 1
                        if depth == 0:
                            break
                    i += 1
                j = src.find("{", i)
                if j == -1:
                    continue
                body = brace_block(src, j)
                if body is None:
                    continue
                out.setdefault(name, []).append(FuncInfo(name=name, file=f, body=body))
    _pkg_funcs_cache[key] = out
    return out


def _resolve_decode(file: Path, body: str) -> tuple[dict[str, tuple[str, str]] | None, str]:
    src = strip_go_comments(file.read_text(encoding="utf-8"))
    matches = re.findall(r"(?:DecodeJSON(?:Known)?|\.Decode)\s*\([^)]*&(\w+)", body)
    for var in dict.fromkeys(matches):
        m = re.search(r"\bvar\s+" + re.escape(var) + r"\s+struct\s*\{", body)
        if m:
            sb = brace_block(body, m.end() - 1)
            if sb is not None:
                return _parse_struct_fields(sb), f"inline:{var}"
        m2 = re.search(
            r"\bvar\s+" + re.escape(var) + r"\s+([A-Za-z_]\w*(?:\.[A-Za-z_]\w*)?)\b",
            body,
        )
        if not m2:
            continue
        typ = m2.group(1)
        if "." in typ:
            alias, tn = typ.split(".", 1)
            imports = _extract_imports(src)
            d = _import_dir(imports.get(alias, ""))
            fields = _find_type_struct(d, tn) if d else None
            if fields is not None:
                return fields, typ
        else:
            fields = _find_type_struct(file.parent, typ)
            if fields is not None:
                return fields, typ
    return None, ""


def _handler_aliases(file: Path, ident: str, src: str) -> list[str]:
    """Collect d.<method> candidates from a local handler variable (e.g. patCreate)."""
    names: list[str] = []
    for line in src.splitlines():
        if re.search(r"\b" + re.escape(ident) + r"\b", line) and (
            "=" in line or ":=" in line
        ):
            names.extend(re.findall(r"\b[A-Za-z_]\w*\.([A-Za-z_]\w*)\b", line))
            names.extend(re.findall(r"\b([A-Za-z_]\w*)\s*\(", line))
    return names


def _resolve_handler(file: Path, expr: str, src: str) -> tuple[str, FuncInfo] | None:
    funcs = package_funcs(file.parent)
    candidates: list[str] = []
    candidates.extend(re.findall(r"\b[A-Za-z_]\w*\.([A-Za-z_]\w*)\b", expr))
    candidates.extend(re.findall(r"\b([A-Za-z_]\w*)\s*\(", expr))
    stripped = expr.strip()
    if re.fullmatch(r"[A-Za-z_]\w*", stripped):
        candidates.extend(_handler_aliases(file, stripped, src))
    ordered: list[str] = []
    for c in candidates:
        if c in funcs and c not in ordered:
            ordered.append(c)
    found_any = False
    for c in ordered:
        for info in funcs[c]:
            if re.search(r"(?:DecodeJSON(?:Known)?|\.Decode)\s*\(", info.body):
                return c, info
            found_any = True
    if found_any:
        # Prefer the last defined handler wrapper when none decodes (caller
        # will report the uncovered schema).
        c = ordered[-1]
        return c, funcs[c][-1]
    return None


def _iter_handle_calls(src: str):
    """Yield (recv, first_arg, handler_expr) for every .Handle/.HandleFunc call."""
    for m in re.finditer(r"\b([A-Za-z_]\w*)\.Handle(?:Func)?\s*\(", src):
        recv = m.group(1)
        start = m.end()
        i = start
        depth = 0
        comma_idx: int | None = None
        end_idx: int | None = None
        state = "code"
        n = len(src)
        while i < n:
            c = src[i]
            if state == "code":
                if c == '"':
                    state = "str"
                elif c == "`":
                    state = "raw"
                elif c == "'":
                    state = "rune"
                elif c == "(":
                    depth += 1
                elif c == ")":
                    if depth == 0:
                        end_idx = i
                        break
                    depth -= 1
                elif c == "," and depth == 0 and comma_idx is None:
                    comma_idx = i
            elif state == "str":
                if c == "\\":
                    i += 1
                elif c == '"':
                    state = "code"
            elif state == "raw":
                if c == "`":
                    state = "code"
            elif state == "rune":
                if c == "\\":
                    i += 1
                elif c == "'":
                    state = "code"
            i += 1
        if comma_idx is None or end_idx is None:
            continue
        yield recv, src[start:comma_idx], src[comma_idx + 1 : end_idx]


def _collect_consts(files: list[Path]) -> dict[str, str]:
    consts: dict[str, str] = {}
    lit = r'("(?:[^"\\]|\\.)*"|`[^`]*`)'
    for f in files:
        if not f.exists():
            continue
        src = strip_go_comments(f.read_text(encoding="utf-8"))
        for m in re.finditer(r"\bconst\s+([A-Za-z_]\w*)\s*=\s*" + lit, src):
            consts[m.group(1)] = _eval_literal(m.group(2))
        for block in re.finditer(r"\bconst\s*\((.*?)\)", src, re.S):
            for m in re.finditer(r"^\s*([A-Za-z_]\w*)\s*=\s*" + lit, block.group(1), re.M):
                consts[m.group(1)] = _eval_literal(m.group(2))
    return consts


def _eval_literal(term: str) -> str:
    term = term.strip()
    if len(term) >= 2 and term[0] == "`" and term[-1] == "`":
        return term[1:-1]
    if len(term) >= 2 and term[0] == '"' and term[-1] == '"':
        inner = term[1:-1]
        return inner.replace('\\"', '"').replace("\\\\", "\\")
    return term


def _split_plus(expr: str) -> list[str]:
    parts: list[str] = []
    cur: list[str] = []
    i = 0
    n = len(expr)
    state = "code"
    while i < n:
        c = expr[i]
        if state == "code":
            if c == '"':
                state = "str"
                cur.append(c)
            elif c == "`":
                state = "raw"
                cur.append(c)
            elif c == "'":
                state = "rune"
                cur.append(c)
            elif c == "+":
                parts.append("".join(cur))
                cur = []
            else:
                cur.append(c)
        elif state == "str":
            cur.append(c)
            if c == "\\" and i + 1 < n:
                i += 1
                cur.append(expr[i])
            elif c == '"':
                state = "code"
        elif state == "raw":
            cur.append(c)
            if c == "`":
                state = "code"
        elif state == "rune":
            cur.append(c)
            if c == "\\" and i + 1 < n:
                i += 1
                cur.append(expr[i])
            elif c == "'":
                state = "code"
        i += 1
    parts.append("".join(cur))
    return [p.strip() for p in parts if p.strip()]


def _eval_route_expr(expr: str, consts: dict[str, str]) -> tuple[str | None, bool]:
    """Evaluate a string concatenation expression.

    Returns (value, has_method_literal). Unresolvable terms make value None;
    has_method_literal tells whether any literal looked like an HTTP method
    prefix (used to fail loudly instead of silently skipping a real route).
    """
    parts: list[str] = []
    has_method_literal = False
    for term in _split_plus(expr):
        if len(term) >= 2 and term[0] in '"`' and term[-1] == term[0]:
            val = _eval_literal(term)
            if re.match(r"^[A-Z]+ ", val):
                has_method_literal = True
            parts.append(val)
        elif term.endswith(".BasePath"):
            parts.append(BASE_PATH_MARKER)
        elif re.fullmatch(r"[A-Za-z_]\w*", term) and term in consts:
            parts.append(consts[term])
        else:
            return None, has_method_literal
    return "".join(parts), has_method_literal


def _collection_base_paths(consts: dict[str, str]) -> list[str]:
    paths: set[str] = set()
    cfg_dir = ROOT / "example" / "internal" / "contentcfg"
    if cfg_dir.is_dir():
        for f in sorted(cfg_dir.glob("*.go")):
            if f.name.endswith("_test.go"):
                continue
            src = strip_go_comments(f.read_text(encoding="utf-8"))
            for m in re.finditer(r"BasePath:\s*([A-Za-z_]\w*|\"[^\"]*\")", src):
                term = m.group(1)
                if term.startswith('"'):
                    val = _eval_literal(term)
                else:
                    val = consts.get(term, "")
                if val:
                    paths.add(val)
    return sorted(paths)


WILDCARD_RE = re.compile(r"\{([A-Za-z_]\w*)\.\.\.\}")


def normalize_route_path(path: str) -> str:
    return WILDCARD_RE.sub(r"{\1}", path)


@dataclass
class GoRoute:
    method: str
    path: str
    file: Path
    handler_expr: str


def go_routes() -> list[GoRoute]:
    consts = _collect_consts(
        [f for f in SCAN_FILES if f.exists() and not f.name.endswith("_test.go")]
        + sorted((ROOT / "example" / "internal" / "contentcfg").glob("*.go"))
    )
    base_paths = _collection_base_paths(consts)
    out: list[GoRoute] = []
    for f in SCAN_FILES:
        if f.name.endswith("_test.go") or not f.exists():
            continue
        src = strip_go_comments(f.read_text(encoding="utf-8"))
        prefixes = re.findall(r'StripPrefix\(\s*"([^"]+)"', src)
        for recv, first_arg, handler_expr in _iter_handle_calls(src):
            value, has_method_literal = _eval_route_expr(first_arg, consts)
            if value is None:
                rel = f.relative_to(ROOT).as_posix()
                if has_method_literal and (rel, first_arg.strip()) not in UNRESOLVED_ROUTE_EXPR_ALLOWLIST:
                    raise SystemExit(
                        f"check_api: cannot resolve route pattern in {f}: {first_arg.strip()} "
                        "(register an explicit constant, or add an explicit UNRESOLVED_ROUTE_EXPR_ALLOWLIST entry with a reason)"
                    )
                continue  # method-less dynamic mount (e.g. mcpMount.Path()) or allowlisted non-API route
            if not re.match(r"^[A-Z]+ /|^[A-Z]+ " + re.escape(BASE_PATH_MARKER), value):
                continue  # method-less mount such as "/metrics" or catch-all "/"
            method, raw_path = value.split(" ", 1)
            paths = [raw_path]
            if BASE_PATH_MARKER in raw_path:
                if not base_paths:
                    raise SystemExit(
                        f"check_api: parameterised route {first_arg.strip()} in {f} has no known collection base paths"
                    )
                paths = [raw_path.replace(BASE_PATH_MARKER, bp) for bp in base_paths]
            for path in paths:
                path = normalize_route_path(path)
                if path.startswith(EXCLUDED_ROUTE_PREFIXES) or (method, path) in EXCLUDED_EXACT_ROUTES:
                    continue
                if path.startswith("/api"):
                    pass
                elif recv == "mux":
                    pass
                else:
                    if len(prefixes) != 1:
                        raise SystemExit(
                            f"check_api: ambiguous sub-mux route in {f} (StripPrefix literals {prefixes}): {method} {path}"
                        )
                    path = prefixes[0] + path
                out.append(GoRoute(method=method, path=path, file=f, handler_expr=handler_expr))
    return out


# ---------------------------------------------------------------------------
# Schema checks
# ---------------------------------------------------------------------------


def _condition_nil_checks(body: str) -> list[str]:  # noqa: D401
    """Return `if` condition strings from a Go function body (with or without parens)."""
    conds: list[str] = []
    n = len(body)
    for m in re.finditer(r"\bif\s+", body):
        i = m.end()
        while i < n and body[i] in " \t\r\n":
            i += 1
        if i < n and body[i] == "(":
            depth = 0
            start = i
            while i < n:
                c = body[i]
                if c == "(":
                    depth += 1
                elif c == ")":
                    depth -= 1
                    if depth == 0:
                        conds.append(body[start + 1 : i])
                        break
                i += 1
            continue
        depth = 0
        start = i
        state = "code"
        while i < n:
            c = body[i]
            if state == "code":
                if c == '"':
                    state = "str"
                elif c == "`":
                    state = "raw"
                elif c == "'":
                    state = "rune"
                elif c == "(":
                    depth += 1
                elif c == ")":
                    depth -= 1
                elif c == "{" and depth == 0:
                    conds.append(body[start:i])
                    break
            elif state == "str":
                if c == "\\":
                    i += 1
                elif c == '"':
                    state = "code"
            elif state == "raw":
                if c == "`":
                    state = "code"
            elif state == "rune":
                if c == "\\":
                    i += 1
                elif c == "'":
                    state = "code"
            i += 1
    return conds


def _presence_enforced(body: str, var: str, go_field: str) -> bool:
    field_pat = re.compile(r"\b" + re.escape(var) + r"\." + re.escape(go_field) + r"\s*==\s*nil")
    nil_count = re.compile(r"==\s*nil\b")
    for cond in _condition_nil_checks(body):
        if field_pat.search(cond) and len(nil_count.findall(cond)) == 1:
            return True
    return False


def schema_issues(
    model: SpecModel, routes: list[GoRoute]
) -> tuple[list[str], int, int]:
    """Compare OpenAPI JSON request schemas against Go decode targets."""
    issues: list[str] = []
    route_map: dict[tuple[str, str], GoRoute] = {}
    for r in routes:
        route_map[(r.method, r.path)] = r

    verified = 0
    skipped = 0
    for key, schema in sorted(model.requests.items()):
        method, path = key
        if not schema.properties:
            skipped += 1
            continue  # raw body / opaque object, nothing to diff
        if key in SCHEMA_CHECK_SKIP:
            skipped += 1
            continue
        reg = route_map.get(key)
        if reg is None:
            issues.append(f"{method} {path}: request schema {schema.name} has no registered Go route to verify against")
            continue
        src = strip_go_comments(reg.file.read_text(encoding="utf-8"))
        resolved = _resolve_handler(reg.file, reg.handler_expr, src)
        if resolved is None:
            issues.append(
                f"{method} {path}: cannot resolve Go handler for request schema {schema.name} "
                f"(handler expr {reg.handler_expr.strip()[:80]!r}) — add a decode target or SCHEMA_CHECK_SKIP entry"
            )
            continue
        hname, finfo = resolved
        fields, typ = _resolve_decode(finfo.file, finfo.body)
        if fields is None:
            issues.append(
                f"{method} {path}: no JSON decode struct found in handler {hname} "
                f"({finfo.file.relative_to(ROOT)}) for request schema {schema.name} — "
                "add an explicit SCHEMA_CHECK_SKIP entry if the body is parsed manually"
            )
            continue
        verified += 1
        props = set(schema.properties)
        go_fields = set(fields.keys())
        extra = sorted(props - go_fields)
        missing_req = sorted(set(schema.required) - go_fields)
        if extra:
            issues.append(
                f"{method} {path}: OpenAPI request schema {schema.name} has properties not accepted by Go "
                f"{typ} ({finfo.file.relative_to(ROOT)}:{hname}): {extra} (strict decoding rejects them with 400)"
            )
        if missing_req:
            issues.append(
                f"{method} {path}: required fields not present in Go {typ}: {missing_req}"
            )
        for req in schema.required:
            if req in fields and fields[req][0].startswith("*"):
                go_field = fields[req][1]
                if not _presence_enforced(finfo.body, _decode_var(finfo.body), go_field):
                    issues.append(
                        f"{method} {path}: OpenAPI marks {req!r} required but Go {typ}.{go_field} is a pointer "
                        f"and handler {hname} does not enforce presence (partial-update semantics)"
                    )
    return issues, verified, skipped


def _decode_var(body: str) -> str:
    m = re.search(r"(?:DecodeJSON(?:Known)?|\.Decode)\s*\([^)]*&(\w+)", body)
    return m.group(1) if m else ""


# ---------------------------------------------------------------------------
# Entry point
# ---------------------------------------------------------------------------


def spec_routes(model: SpecModel) -> set[tuple[str, str]]:
    return model.routes


def main() -> int:
    if not SPEC.exists():
        raise SystemExit(f"check_api: spec missing: {SPEC}")
    text = SPEC.read_text(encoding="utf-8")
    model, backend = spec_model(text)
    code = go_routes()

    spec_set = spec_routes(model)
    code_set = {(r.method, r.path) for r in code}
    spec_only = sorted(spec_set - code_set)
    code_only = sorted(code_set - spec_set)
    print(f"spec routes: {len(spec_set)}  code routes: {len(code_set)}  (spec parser: {backend})")
    if spec_only:
        print("\n[spec-only] in spec but not registered in Go:")
        for m, p in spec_only:
            print(f"  {m:7s} {p}")
    if code_only:
        print("\n[code-only] registered in Go but missing from spec:")
        for m, p in code_only:
            print(f"  {m:7s} {p}")

    failures = False
    if spec_only or code_only:
        failures = True

    if model.path_param_issues:
        print("\n[path-params] OpenAPI path template / parameter mismatches:")
        for issue in model.path_param_issues:
            print(f"  {issue}")
        failures = True

    # info.version must track the framework release manifest.
    if model.info_version and VERSIONS.exists():
        try:
            manifest = json.loads(VERSIONS.read_text(encoding="utf-8"))
            want = str(manifest.get("goModule") or "").lstrip("v")
            if want and model.info_version != want:
                print(
                    f"\n[version] docs/openapi.yaml info.version={model.info_version!r} "
                    f"!= versions.json goModule {manifest.get('goModule')!r} (expected {want!r})"
                )
                failures = True
        except (OSError, ValueError):
            pass

    issues, verified, skipped = schema_issues(model, code)
    print(f"schema checks: {verified} JSON request bodies verified, {skipped} skipped")
    if issues:
        print("\n[schema] request-body / Go decode drift:")
        for issue in issues:
            print(f"  {issue}")
        failures = True

    if failures:
        print("\nFAIL: API spec drift detected")
        return 1
    print("OK: docs/openapi.yaml matches Go routes, path params, request schemas and version")
    return 0


if __name__ == "__main__":
    sys.exit(main())
