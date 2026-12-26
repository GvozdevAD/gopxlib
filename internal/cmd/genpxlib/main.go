// Command genpxlib regenerates the bundled pxlib 0.6.10 sources for the
// gopxlib internal/native package from the original release archive.
//
// It is a maintainer tool. A regular `go build` of the module never runs
// it; the generated pxb_*.c and pxb_*.h files are checked in next to the
// cgo bridge.
//
// Usage:
//
//	go run ./internal/cmd/genpxlib <pxlib_0.6.10.orig.tar.xz> <output-dir>
//
// The command verifies the archive SHA-256 before any output file is
// examined or written, applies the fixed transformations documented in
// this directory's README, and refuses to overwrite any file that already
// exists in the output directory. Extraction needs `xz` and `tar` on the
// PATH (the Go standard library has no xz decoder); the extraction
// workspace is kept for inspection and nothing is deleted.
//
// Output: exactly ten pxb_*.c translation units and fifteen pxb_*.h
// headers (ten internal, three rendered from public templates,
// pxb_paradox-mp.h, and pxb_config.h). A manifest with the source and the
// result SHA-256 of every file is printed to stdout.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	archiveSHA256 = "01e71e59c1aef9811af9fb7828b69108671671f801cd1fe392d75ea1aadfb355"
	rootDir       = "pxlib-0.6.10"

	// bundledTag is the first line of every bundled translation unit.
	// It keeps the unit out of the two external link modes and out of
	// px_make builds, where a prepared pxlib library is linked instead.
	bundledTag = "//go:build cgo && !px_static && !px_dynamic && !px_make\n\n"
)

// localHeaders are the pxlib headers that the bundled copy rewrites to
// pxb_ names. The prefix keeps the bundled headers from shadowing, or
// being shadowed by, the external public headers in either direction.
var localHeaders = []string{
	"config.h",
	"paradox.h",
	"paradox-gsf.h",
	"paradox-mp.h",
	"pxversion.h",
	"fileformat.h",
	"sdncal.h",
	"px_crypt.h",
	"px_encode.h",
	"px_error.h",
	"px_head.h",
	"px_io.h",
	"px_intern.h",
	"px_memory.h",
	"px_misc.h",
}

type file struct {
	src  string // path inside the archive, under pxlib-0.6.10/
	dst  string // file name written to the output directory
	kind string // "c", "header", "template" or "config"
	note string // short role, for the manifest
}

// files is the fixed input list agreed for the bundled build: ten C
// units, ten internal headers, three headers rendered from public
// templates, paradox-mp.h, and the configuration rendered from
// cmakeconfig.h.in.
var files = []file{
	{src: "src/gregor.c", dst: "pxb_gregor.c", kind: "c", note: "calendar conversions"},
	{src: "src/paradox.c", dst: "pxb_paradox.c", kind: "c", note: "core PX_* API"},
	{src: "src/px_crypt.c", dst: "pxb_px_crypt.c", kind: "c", note: "block cipher for DB and MB"},
	{src: "src/px_encode.c", dst: "pxb_px_encode.c", kind: "c", note: "encodings (iconv and recode disabled)"},
	{src: "src/px_error.c", dst: "pxb_px_error.c", kind: "c", note: "pxlib error handler"},
	{src: "src/px_head.c", dst: "pxb_px_head.c", kind: "c", note: "DB header and data blocks"},
	{src: "src/px_io.c", dst: "pxb_px_io.c", kind: "c", note: "stream I/O"},
	{src: "src/px_memory.c", dst: "pxb_px_memory.c", kind: "c", note: "pxlib memory allocator"},
	{src: "src/px_memprof.c", dst: "pxb_px_memprof.c", kind: "c", note: "PX_mp_* memory profile"},
	{src: "src/px_misc.c", dst: "pxb_px_misc.c", kind: "c", note: "byte-order and small utilities"},

	{src: "src/fileformat.h", dst: "pxb_fileformat.h", kind: "header", note: "on-disk header structs"},
	{src: "src/px_crypt.h", dst: "pxb_px_crypt.h", kind: "header", note: "internal"},
	{src: "src/px_encode.h", dst: "pxb_px_encode.h", kind: "header", note: "internal"},
	{src: "src/px_error.h", dst: "pxb_px_error.h", kind: "header", note: "internal"},
	{src: "src/px_head.h", dst: "pxb_px_head.h", kind: "header", note: "internal"},
	{src: "src/px_io.h", dst: "pxb_px_io.h", kind: "header", note: "internal"},
	{src: "src/px_intern.h", dst: "pxb_px_intern.h", kind: "header", note: "internal typedefs"},
	{src: "src/px_memory.h", dst: "pxb_px_memory.h", kind: "header", note: "internal"},
	{src: "src/px_misc.h", dst: "pxb_px_misc.h", kind: "header", note: "internal"},
	{src: "src/sdncal.h", dst: "pxb_sdncal.h", kind: "header", note: "calendar macros"},

	{src: "include/paradox.h.in", dst: "pxb_paradox.h", kind: "template", note: "public API, from template"},
	{src: "include/paradox-gsf.h.in", dst: "pxb_paradox-gsf.h", kind: "template", note: "pxdoc_t, from template"},
	{src: "include/pxversion.h.in", dst: "pxb_pxversion.h", kind: "template", note: "version macros, from template"},
	{src: "include/paradox-mp.h", dst: "pxb_paradox-mp.h", kind: "header", note: "PX_mp_* declarations"},

	{src: "cmakeconfig.h.in", dst: "pxb_config.h", kind: "config", note: "configuration, rendered like the CMake recipe"},
}

type result struct {
	src        string
	dst        string
	kind       string
	note       string
	srcSHA256  string
	dstSHA256  string
	transforms []string
	body       []byte
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: genpxlib <pxlib_0.6.10.orig.tar.xz> <output-dir>")
		os.Exit(2)
	}
	archive, outDir := os.Args[1], os.Args[2]
	if err := run(archive, outDir); err != nil {
		fmt.Fprintln(os.Stderr, "genpxlib:", err)
		os.Exit(1)
	}
}

func run(archive, outDir string) error {
	// 1. Verify the archive before any other work is done.
	sum, err := fileSHA256(archive)
	if err != nil {
		return err
	}
	if sum != archiveSHA256 {
		return fmt.Errorf("archive SHA-256 %s does not match the expected %s; nothing was written", sum, archiveSHA256)
	}

	// 2. Extract into a fresh workspace that is kept for inspection.
	workspace, err := os.MkdirTemp("", "genpxlib-work.")
	if err != nil {
		return err
	}
	if err := extract(archive, workspace); err != nil {
		return err
	}
	root := filepath.Join(workspace, rootDir)
	for _, f := range files {
		if _, err := os.Stat(filepath.Join(root, f.src)); err != nil {
			return fmt.Errorf("archive input %s: %w", f.src, err)
		}
	}

	// 3. Transform in memory.
	results := make([]result, 0, len(files))
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(root, f.src))
		if err != nil {
			return err
		}
		body, transforms, err := transform(f, raw)
		if err != nil {
			return fmt.Errorf("%s: %w", f.dst, err)
		}
		if err := verify(f.dst, body); err != nil {
			return fmt.Errorf("%s: %w", f.dst, err)
		}
		results = append(results, result{
			src:        rootDir + "/" + f.src,
			dst:        f.dst,
			kind:       f.kind,
			note:       f.note,
			srcSHA256:  sha256hex(raw),
			dstSHA256:  sha256hex(body),
			transforms: transforms,
			body:       body,
		})
	}

	// 4. Refuse to overwrite anything before the first write.
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	var existing []string
	for _, r := range results {
		if _, err := os.Stat(filepath.Join(outDir, r.dst)); err == nil {
			existing = append(existing, r.dst)
		}
	}
	if len(existing) > 0 {
		return fmt.Errorf("output already exists, not overwritten: %s", strings.Join(existing, ", "))
	}
	for _, r := range results {
		if err := os.WriteFile(filepath.Join(outDir, r.dst), r.body, 0o644); err != nil {
			return err
		}
	}

	// 5. Manifest: source and result hashes are distinct values.
	names := make([]string, len(results))
	byName := make(map[string]result, len(results))
	for i, r := range results {
		names[i] = r.dst
		byName[r.dst] = r
	}
	sort.Strings(names)
	fmt.Println("dst\tsrc\tsrc_sha256\tdst_sha256\tkind\tnote\ttransforms")
	for _, name := range names {
		r := byName[name]
		fmt.Printf("%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			r.dst, r.src, r.srcSHA256, r.dstSHA256, r.kind, r.note, strings.Join(r.transforms, ","))
	}
	fmt.Printf("workspace kept at %s\n", workspace)
	return nil
}

// transform applies the fixed transformations described in README.md to
// one input file.
func transform(f file, raw []byte) ([]byte, []string, error) {
	body := raw
	var t []string
	var n int
	var sub []string
	switch f.kind {
	case "c":
		body, n = rewriteIncludes(body)
		if n > 0 {
			t = append(t, fmt.Sprintf("include-rewrite x%d", n))
		}
		if f.dst == "pxb_paradox.c" {
			body = normalizeWindowsIncludes(body)
			t = append(t, "windows-include-case")
		}
		body = append([]byte(bundledTag), body...)
		t = append(t, "build-tag")
	case "header", "template":
		body, n = rewriteIncludes(body)
		if n > 0 {
			t = append(t, fmt.Sprintf("include-rewrite x%d", n))
		}
		if f.kind == "template" {
			body, sub = renderTemplate(f.dst, body)
			t = append(t, "template:"+strings.Join(sub, ","))
		}
	case "config":
		var err error
		body, sub, err = renderConfig(body)
		if err != nil {
			return nil, nil, err
		}
		t = append(t, "template:"+strings.Join(sub, ","))
	}
	return body, t, nil
}

// rewriteIncludes rewrites #include directives for the known local pxlib
// headers, in both the quoted and the angle-bracketed form, to the pxb_
// names. Only complete header names at the end of an include directive
// are touched; comments and other text are left as-is.
func rewriteIncludes(body []byte) ([]byte, int) {
	total := 0
	for _, name := range localHeaders {
		re := regexp.MustCompile(`(#\s*include\s*)(["<])` + regexp.QuoteMeta(name) + `([">])`)
		if matches := re.FindAll(body, -1); len(matches) > 0 {
			body = re.ReplaceAll(body, []byte("${1}${2}pxb_"+name+"${3}"))
			total += len(matches)
		}
	}
	return body, total
}

// normalizeWindowsIncludes lowers the two Windows system header names in
// the generated paradox unit, as the CMake recipe does for MinGW.
func normalizeWindowsIncludes(body []byte) []byte {
	body = bytes.ReplaceAll(body, []byte("#include <Windows.h>"), []byte("#include <windows.h>"))
	body = bytes.ReplaceAll(body, []byte("#include <Winbase.h>"), []byte("#include <winbase.h>"))
	return body
}

// renderTemplate substitutes the fixed template values used by the CMake
// recipe for the three public headers.
func renderTemplate(dst string, body []byte) ([]byte, []string) {
	sub := map[string]string{}
	switch dst {
	case "pxb_paradox.h":
		sub = map[string]string{"@PX_HAVE_RECODE@": "0", "@PX_HAVE_ICONV@": "0"}
	case "pxb_paradox-gsf.h":
		sub = map[string]string{"@HAVE_GSF@": "0"}
	case "pxb_pxversion.h":
		sub = map[string]string{
			"@PXLIB_MAJOR_VERSION@":  "0",
			"@PXLIB_MINOR_VERSION@":  "6",
			"@PXLIB_MICRO_VERSION@":  "10",
			"@PXLIB_DOTTED_VERSION@": "0.6.10",
		}
	}
	var names []string
	for k := range sub {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		body = bytes.ReplaceAll(body, []byte(k), []byte(sub[k]))
	}
	return body, names
}

// renderConfig renders cmakeconfig.h.in the way the CMake recipe does:
// #cmakedefine lines resolve against the recipe's variables and @VAR@
// placeholders expand to the variable or the empty string.
func renderConfig(body []byte) ([]byte, []string, error) {
	vars := map[string]string{
		"CMAKE_INSTALL_PREFIX":  "/usr/local",
		"CPACK_PACKAGE_NAME":    "pxlib",
		"CPACK_PACKAGE_VERSION": "0.6.10",
		"HAVE_STDINT_H":         "1",
	}
	reCmake := regexp.MustCompile(`^#cmakedefine (\S+)(?: (.*))?$`)
	reVar := regexp.MustCompile(`@\w+@`)
	var out []string
	for line := range strings.SplitSeq(string(body), "\n") {
		if m := reCmake.FindStringSubmatch(line); m != nil {
			name := m[1]
			if name == "WORDS_BIGENDIAN" {
				// The CMake recipe defines WORDS_BIGENDIAN for big-endian
				// targets and leaves it undefined on little-endian ones.
				// The bundled copy is one file for every target, so the
				// target byte order is decided by the compiler instead of
				// by the host that generated this file.
				out = append(out,
					"#if defined(__BYTE_ORDER__) && __BYTE_ORDER__ == __ORDER_BIG_ENDIAN__",
					"#define WORDS_BIGENDIAN 1",
					"#endif")
				continue
			}
			if recipe, ok := vars[name]; ok {
				if m[2] != "" && recipe != m[2] {
					return nil, nil, fmt.Errorf(
						"config: template value %q for %s disagrees with the recipe value %q",
						m[2], name, recipe)
				}
				if m[2] != "" {
					out = append(out, "#define "+name+" "+m[2])
					continue
				}
				out = append(out, "#define "+name)
				continue
			}
			out = append(out, "/* #undef "+name+" */")
			continue
		}
		line = reVar.ReplaceAllStringFunc(line, func(v string) string {
			name := strings.Trim(v, "@")
			if value, ok := vars[name]; ok {
				return value
			}
			return ""
		})
		out = append(out, line)
	}
	var names []string
	for k := range vars {
		names = append(names, k)
	}
	sort.Strings(names)
	return []byte(strings.Join(out, "\n")), names, nil
}

// verify fails the run when a result still carries a template placeholder
// or an include of a local header that was not rewritten.
func verify(dst string, body []byte) error {
	if s := regexp.MustCompile(`@\w+@`).FindAll(body, -1); len(s) > 0 {
		return fmt.Errorf("unresolved template placeholder %v", s)
	}
	for _, name := range localHeaders {
		re := regexp.MustCompile(`#\s*include\s*(["<])` + regexp.QuoteMeta(name) + `([">])`)
		if m := re.FindAll(body, -1); len(m) > 0 {
			return fmt.Errorf("unrewritten local include %q", name)
		}
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sha256hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// extract runs `xz -dc archive | tar -x -C dir`. Both tools must already
// be installed; this command never installs anything.
func extract(archive, dir string) error {
	unxz := exec.Command("xz", "-dc", archive)
	stream, err := unxz.StdoutPipe()
	if err != nil {
		return err
	}
	unxz.Stderr = os.Stderr
	tar := exec.Command("tar", "-x", "-C", dir)
	tar.Stdin = stream
	tar.Stderr = os.Stderr
	if err := unxz.Start(); err != nil {
		return err
	}
	if err := tar.Run(); err != nil {
		return fmt.Errorf("tar: %w", err)
	}
	if err := unxz.Wait(); err != nil {
		return fmt.Errorf("xz: %w", err)
	}
	return nil
}
