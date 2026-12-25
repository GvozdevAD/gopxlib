//go:build cgo && !px_static && !px_dynamic && !px_make

// Package native: bundled pxlib mode (the default, no special tags).
//
// The ten pxb_*.c units in this package provide the PX_* symbols,
// pxb_config.h is the rendered configuration, and the bridge uses the
// generated pxb_paradox.h. No pxlib library, no prepared include
// directory, and no rpath entry for pxlib are involved.
package native

/*
#cgo CFLAGS: -DGOPX_BUNDLED_PXLIB=1
#cgo CFLAGS: -DHAVE_CONFIG_H
*/
import "C"
