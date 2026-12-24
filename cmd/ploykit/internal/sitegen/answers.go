// Package sitegen implements the site.yaml contract, the generated-file
// renderer and the new-site generator shared by cmd/ploykit and the upgrade
// engine.
package sitegen

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/haozing/ploykit/content"
	"go.yaml.in/yaml/v3"
)

// Answers is the typed view of site.yaml (the site factory contract).
type Answers struct {
	Name         string       `yaml:"name" json:"name"`
	Description  string       `yaml:"description" json:"description"`
	Domain       string       `yaml:"domain" json:"domain"`
	Lang         string       `yaml:"lang" json:"lang"`
	DefaultLang  string       `yaml:"default_lang" json:"default_lang"`
	Theme        string       `yaml:"theme" json:"theme"`
	Collections  []Collection `yaml:"collections" json:"collections"`
	Integrations Integrations `yaml:"integrations" json:"integrations"`
	Pages        []string     `yaml:"pages" json:"pages"`
}

// Collection mirrors site.yaml collections[].
type Collection struct {
	Key       string   `yaml:"key" json:"key"`
	Base      string   `yaml:"base" json:"base"`
	PageSize  int      `yaml:"pageSize" json:"pageSize"`
	Tags      bool     `yaml:"tags" json:"tags"`
	Templates []string `yaml:"templates" json:"templates"`
}

// Integrations mirrors site.yaml integrations{}.
type Integrations struct {
	GA4             string `yaml:"ga4" json:"ga4"`
	IndexNow        bool   `yaml:"indexnow" json:"indexnow"`
	GSCVerification string `yaml:"gsc_verification" json:"gsc_verification"`
	LlmsTxt         bool   `yaml:"llms_txt" json:"llms_txt"`
}

var (
	langRE         = regexp.MustCompile(`^[a-z]{2,8}(?:-[A-Z]{2,8})?$`)
	ga4RE          = regexp.MustCompile(`^G-[A-Za-z0-9]{4,32}$`)
	templateNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

// ParseAnswers strictly decodes site.yaml into Answers and validates/normalizes
// it. Unknown fields are rejected so typos in the contract fail loudly.
func ParseAnswers(data []byte) (Answers, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var a Answers
	if err := dec.Decode(&a); err != nil {
		if err == io.EOF {
			return Answers{}, fmt.Errorf("site.yaml is empty")
		}
		return Answers{}, fmt.Errorf("site.yaml: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Answers{}, fmt.Errorf("site.yaml: multiple YAML documents are not supported")
		}
		return Answers{}, fmt.Errorf("site.yaml: %w", err)
	}
	return NormalizeAnswers(a)
}

// NormalizeAnswers trims, fills defaults and validates the answers. Collection
// normalization reuses content.NormalizeCollections so the generator and the
// runtime agree on keys/base paths/page sizes.
func NormalizeAnswers(a Answers) (Answers, error) {
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" {
		return Answers{}, fmt.Errorf("site.yaml: name is required")
	}
	a.Description = strings.TrimSpace(a.Description)
	a.Domain = strings.TrimSpace(a.Domain)
	if a.Domain == "" {
		return Answers{}, fmt.Errorf("site.yaml: domain is required")
	}
	if strings.ContainsAny(a.Domain, " \t\r\n/") {
		return Answers{}, fmt.Errorf("site.yaml: domain %q must be a hostname like example.com", a.Domain)
	}

	lang := normalizeLang(a.Lang)
	if !langRE.MatchString(lang) {
		return Answers{}, fmt.Errorf("site.yaml: lang %q is invalid (expected e.g. en or zh-CN)", a.Lang)
	}
	a.Lang = lang

	if strings.TrimSpace(a.DefaultLang) == "" {
		a.DefaultLang = a.Lang
	} else {
		defaultLang := normalizeLang(a.DefaultLang)
		if !langRE.MatchString(defaultLang) {
			return Answers{}, fmt.Errorf("site.yaml: default_lang %q is invalid", a.DefaultLang)
		}
		a.DefaultLang = defaultLang
	}

	a.Theme = strings.TrimSpace(a.Theme)
	if a.Theme == "" {
		a.Theme = "default"
	}

	if len(a.Collections) == 0 {
		return Answers{}, fmt.Errorf("site.yaml: at least one collection is required")
	}
	rawCols := make([]content.Collection, len(a.Collections))
	for i, c := range a.Collections {
		rawCols[i] = content.Collection{
			Key:      c.Key,
			BasePath: c.Base,
			PageSize: c.PageSize,
			Tags:     c.Tags,
		}
		seenTpl := map[string]bool{}
		for j, tpl := range c.Templates {
			tpl = strings.TrimSpace(tpl)
			if tpl == "" || utf8.RuneCountInString(tpl) > 64 || !templateNameRE.MatchString(tpl) {
				return Answers{}, fmt.Errorf("site.yaml: collections[%d] (%s): template %q must be lowercase a-z/0-9/-_", i, c.Key, tpl)
			}
			if seenTpl[tpl] {
				return Answers{}, fmt.Errorf("site.yaml: collections[%d] (%s): duplicate template %q", i, c.Key, tpl)
			}
			seenTpl[tpl] = true
			a.Collections[i].Templates[j] = tpl
		}
	}
	normCols, err := content.NormalizeCollections(rawCols)
	if err != nil {
		return Answers{}, fmt.Errorf("site.yaml: collections: %w", err)
	}
	for i := range a.Collections {
		a.Collections[i].Key = normCols[i].Key
		a.Collections[i].Base = normCols[i].BasePath
		a.Collections[i].PageSize = normCols[i].PageSize
		a.Collections[i].Tags = normCols[i].Tags
	}

	a.Integrations.GA4 = strings.TrimSpace(a.Integrations.GA4)
	if a.Integrations.GA4 != "" && !ga4RE.MatchString(a.Integrations.GA4) {
		return Answers{}, fmt.Errorf("site.yaml: integrations.ga4 must look like G-XXXXXXXXXX")
	}
	a.Integrations.GSCVerification = strings.TrimSpace(a.Integrations.GSCVerification)

	if a.Pages != nil {
		pages := make([]string, 0, len(a.Pages))
		seen := map[string]bool{}
		for _, p := range a.Pages {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			if seen[p] {
				return Answers{}, fmt.Errorf("site.yaml: duplicate page %q", p)
			}
			seen[p] = true
			pages = append(pages, p)
		}
		a.Pages = pages
	}
	return a, nil
}

func normalizeLang(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "_", "-"))
	if s == "" {
		return ""
	}
	parts := strings.Split(s, "-")
	parts[0] = strings.ToLower(parts[0])
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.ToUpper(parts[i])
	}
	return strings.Join(parts, "-")
}

// MergeReport records site.yaml fields added from the new template defaults or
// removed because the new template no longer declares them.
type MergeReport struct {
	Added   []string
	Removed []string
}

// MergeSiteYAML merges the user's current site.yaml with the new template's
// default site.yaml:
//   - values present in current are preserved (mappings are merged recursively
//     so new nested defaults such as integrations.gsc_verification appear);
//   - fields present only in the template defaults are added with their default;
//   - fields present only in current are reported and dropped.
//
// User comments and key ordering are preserved by merging yaml.Node trees.
func MergeSiteYAML(current, defaults []byte) ([]byte, MergeReport, error) {
	var report MergeReport
	curDoc, err := decodeYAMLDoc(current)
	if err != nil {
		return nil, report, fmt.Errorf("current site.yaml: %w", err)
	}
	defDoc, err := decodeYAMLDoc(defaults)
	if err != nil {
		return nil, report, fmt.Errorf("template site.yaml: %w", err)
	}
	merged, err := mergeMapping(curDoc.Content[0], defDoc.Content[0], "", &report)
	if err != nil {
		return nil, report, err
	}
	curDoc.Content[0] = merged

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(curDoc); err != nil {
		return nil, report, fmt.Errorf("encode merged site.yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, report, fmt.Errorf("encode merged site.yaml: %w", err)
	}
	out := buf.Bytes()
	if _, err := ParseAnswers(out); err != nil {
		return nil, report, fmt.Errorf("merged site.yaml is invalid: %w", err)
	}
	return out, report, nil
}

func decodeYAMLDoc(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) == 0 {
		return nil, fmt.Errorf("empty document")
	}
	root := derefNode(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("top level must be a mapping")
	}
	doc.Content[0] = root
	return &doc, nil
}

func derefNode(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

func joinYAMLPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func mergeMapping(user, def *yaml.Node, prefix string, report *MergeReport) (*yaml.Node, error) {
	user = derefNode(user)
	def = derefNode(def)
	if user == nil || def == nil {
		return nil, fmt.Errorf("site.yaml: null mapping at %q", prefix)
	}
	if user.Kind != yaml.MappingNode {
		// Non-mapping user values (scalars, sequences, null) are kept verbatim.
		return user, nil
	}
	if def.Kind != yaml.MappingNode {
		return user, nil
	}
	defByKey := make(map[string]*yaml.Node, len(def.Content)/2)
	for i := 0; i+1 < len(def.Content); i += 2 {
		defByKey[def.Content[i].Value] = def.Content[i+1]
	}
	out := &yaml.Node{
		Kind:        yaml.MappingNode,
		Tag:         "!!map",
		Style:       user.Style,
		HeadComment: user.HeadComment,
		LineComment: user.LineComment,
		FootComment: user.FootComment,
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(user.Content); i += 2 {
		k := user.Content[i]
		v := user.Content[i+1]
		dv, ok := defByKey[k.Value]
		if !ok {
			report.Removed = append(report.Removed, joinYAMLPath(prefix, k.Value))
			continue
		}
		mergedVal := v
		if derefNode(v).Kind == yaml.MappingNode && derefNode(dv).Kind == yaml.MappingNode {
			mv, err := mergeMapping(v, dv, joinYAMLPath(prefix, k.Value), report)
			if err != nil {
				return nil, err
			}
			mergedVal = mv
		}
		out.Content = append(out.Content, k, mergedVal)
		seen[k.Value] = true
	}
	for i := 0; i+1 < len(def.Content); i += 2 {
		k := def.Content[i]
		v := def.Content[i+1]
		if seen[k.Value] {
			continue
		}
		out.Content = append(out.Content, k, v)
		report.Added = append(report.Added, joinYAMLPath(prefix, k.Value))
	}
	return out, nil
}

// MarshalAnswers encodes answers as canonical site.yaml YAML (2-space indent).
// Used when an answers schema migration rewrites site.yaml.
func MarshalAnswers(a Answers) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(a); err != nil {
		return nil, fmt.Errorf("encode site.yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("encode site.yaml: %w", err)
	}
	return buf.Bytes(), nil
}
