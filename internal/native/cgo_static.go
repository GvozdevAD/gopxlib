//go:build cgo && px_static && !px_dynamic

// Package native: external static pxlib mode (px_static, with or without
// px_make).
//
// Links the prepared libgopx_static.a. Without px_make the development
// fallback paths in this checkout (internal/native/include and
// .build/lib) apply; with px_make the paths come from the environment
// (Make or CGO_*FLAGS).
package native

/*
#cgo LDFLAGS: -lgopx_static
#cgo !px_make CFLAGS: -I${SRCDIR}/include
#cgo !px_make LDFLAGS: -L${SRCDIR}/../../.build/lib
*/
import "C"
