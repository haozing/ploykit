package main

import (
	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/platform/renderx"
)

// globalRenderRegistrar adapts renderx's package-level registration functions
// to content.RouteRegistrar (cmd/render passes its own Registry; one
// registration source, two hosts).
type globalRenderRegistrar struct{}

func (globalRenderRegistrar) RegisterPaths(pattern string, fn renderx.PathsFn) {
	renderx.RegisterPaths(pattern, fn)
}

func (globalRenderRegistrar) RegisterLoader(pattern string, fn renderx.LoaderFn) {
	renderx.RegisterLoader(pattern, fn)
}

func (globalRenderRegistrar) RegisterDep(pagePattern, dependsOnPattern string) {
	renderx.RegisterDep(pagePattern, dependsOnPattern)
}

// keep content imported for the RouteRegistrar implementation shape.
var _ content.RouteRegistrar = globalRenderRegistrar{}
