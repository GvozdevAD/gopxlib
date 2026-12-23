# gopxlib

gopxlib — Go-обёртка над pxlib для чтения таблиц Paradox: строки, поля
типов Long и Alpha, NULL-поля, а также декодирование текста в CP850,
CP866, Windows-1251 и Windows-1252.

## Быстрый старт

```go
tbl, err := gopxlib.Open("people.db")
if err != nil { return err }
defer tbl.Close()

for row, err := range tbl.Rows() {
    if err != nil { return err }
    name, _ := row.Get("NAME")
    fmt.Println(name)
}
```

## Кодировки

Кодовая страница текста берётся из заголовка таблицы. Явные настройки
приоритетнее заголовка:

```go
// Данные в CP866, даже если заголовок говорит 1252.
tbl, err := gopxlib.Open("base.db", gopxlib.WithEncoding("cp866"))

// Имена полей в Windows-1251, значения — по заголовку.
tbl, err = gopxlib.Open("base.db", gopxlib.WithFieldNameEncoding("windows-1251"))
```

Имена кодировок регистронезависимы: `CP866`, `cp866`, `IBM-CP866`, `866`,
`windows-1251`, `1251` и т. п. Неизвестное имя — ошибка `ErrUnknownEncoding`.

Если кодовая страница в заголовке неизвестна, таблица открывается в ASCII-режиме,
а первый не-ASCII байт в имени или значении возвращает `ErrUndecodable` —
тихой подстановки нет: перечти таблицу с явной кодировкой.
