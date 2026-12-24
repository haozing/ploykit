package main

import "embed"

// The Vite build output (web/dist, including the prerender tree and the SSR
// bundle) is copied into cmd/app/frontend by `make build` / the Dockerfile
// build stage. .placeholder keeps the directory existent in a fresh checkout.
//
//go:embed all:frontend
var frontendFS embed.FS
