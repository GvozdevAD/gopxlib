# gopxlib

gopxlib reads Paradox tables from Go.

## Iterate rows

```go
tbl, err := gopxlib.Open("people.db")
if err != nil {
    return err
}
defer tbl.Close()

for row, err := range tbl.Rows() {
    if err != nil {
        return err
    }
    name, _ := row.Get("NAME")
    fmt.Println(name)
}
```

## Read one record

```go
row, err := tbl.Read(0)
if err != nil {
    return err
}
id, _ := row.Get("ID")
name, ok := row.Get("NAME")
```

`Get` returns `(nil, true)` for NULL and `(nil, false)` for an unknown field.

## Schema

```go
fields, err := tbl.Fields()
if err != nil {
    return err
}
for _, f := range fields {
    fmt.Println(f.Name, f.Kind, f.Size)
}
```

## Encoding

The table header supplies the default code page. An explicit option wins:

```go
tbl, err := gopxlib.Open("base.db", gopxlib.WithEncoding("cp866"))

tbl, err = gopxlib.Open("base.db", gopxlib.WithFieldNameEncoding("windows-1251"))
```

## License

gopxlib is free software under the GNU General Public License, version 2
or (at your option) any later version. See `LICENSE` and `NOTICE`.

Builds download and link pxlib 0.6.10. That library keeps its own license
terms, which are recorded in `NOTICE`.
