//go:build cgo && !px_static && px_dynamic && !px_make

// Package native: development fallbacks for the external dynamic mode
// without px_make (a direct `go build -tags px_dynamic` after preparing
// the host library in this checkout).
package native

/*
#cgo CFLAGS: -I${SRCDIR}/include
#cgo LDFLAGS: -L${SRCDIR}/../../.build/lib
#cgo linux LDFLAGS: -Wl,-rpath,${SRCDIR}/../../.build/lib
#cgo darwin LDFLAGS: -Wl,-rpath,${SRCDIR}/../../.build/lib
*/
import "C"
