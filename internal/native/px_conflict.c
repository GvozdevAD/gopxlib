//go:build px_static && px_dynamic

// px_static and px_dynamic select two different prepared pxlib artifacts
// (a static archive and a shared library) and are mutually exclusive.
// Fail at preprocessing, before linking, with a clear diagnostic.
#error gopxlib: the px_static and px_dynamic tags are mutually exclusive; remove one of them
