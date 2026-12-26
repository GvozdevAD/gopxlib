//go:build cgo && !px_static && (px_dynamic || px_make)

// Package native: external dynamic pxlib mode (px_dynamic, px_make, or
// both).
//
// Links the prepared shared library (libpx.so, libpx.dylib, or px.dll).
// The library and include paths come from the environment (Make or
// CGO_*FLAGS); the development fallbacks live in cgo_dynamic_dev.go and
// apply only without px_make.
package native

/*
#cgo LDFLAGS: -lpx
*/
import "C"
