// Code generated from site.yaml by ploykit. DO NOT EDIT.
//
// This file is the compiled site declaration: the runtime never parses yaml
// (one source of truth). Edit ../../site.yaml and run `ploykit site render`
// (or `ploykit site upgrade` when the template version changes); local
// edits to this file are detected by the hash check and backed up to
// site.go.ploykit-local.
package site

import (
	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/content"
)

// CollectionTemplates mirrors site.yaml collections[].templates. It is kept
// for content-template tooling (Phase 5); the runtime collection declaration
// below is the authoritative route/loader input.
var CollectionTemplates = map[string][]string{
	"guides": {"article", "comparison", "alternative"},
}

// Config returns the site declaration rendered from site.yaml.
//
// MultiLang is true: the /lang/:lang/... route family is registered for every
// collection alongside the default-language routes (the generator can derive
// this from site.yaml in a later schema revision).
func Config() app.SiteConfig {
	return app.SiteConfig{
		Name:        "MySite",
		Domain:      "example.com",
		Lang:        "en",
		DefaultLang: "en",
		MultiLang:   true,
		Collections: []content.Collection{
			{
				Key:      "guides",
				BasePath: "/guides",
				PageSize: 12,
				Tags:     true,
			},
		},
		Integrations: app.Integrations{
			GA4:             "",
			IndexNow:        true,
			GSCVerification: "",
		},
	}
}
