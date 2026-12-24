package gopxlib

import (
	"fmt"

	"github.com/GvozdevAD/gopxlib/internal/native"
)

// Row is a snapshot of one record. A Row holds decoded Go values and does
// not reference the Table, so it stays readable after Table.Close. Copying
// a Row shares its decoded values, which are immutable.
type Row struct {
	values []rowValue
}

// rowValue is one decoded field of a Row. Value is nil for a NULL field.
type rowValue struct {
	name  string
	value any // int32, int16, float64, bool or string; nil for NULL
}

// Get returns the value of the field named name and whether the field is
// part of the row.
//
// A NULL field returns (nil, true); a name that is not part of the row
// returns (nil, false). A Long or AutoInc field returns an int32, a Short
// field returns an int16, a Number field returns a float64, a Logical field
// returns a bool, and an Alpha field returns the stored string: significant
// spaces are preserved and only the NUL padding is dropped.
func (r Row) Get(name string) (any, bool) {
	for _, v := range r.values {
		if v.name == name {
			return v.value, true
		}
	}
	return nil, false
}

// newRow builds a Row from decoded native values, or fails when the table
// contains a field type this release cannot decode or a text field holds a
// byte the selected code page does not map.
func (t *Table) newRow(index int, vals []native.Value) (Row, error) {
	row := Row{values: make([]rowValue, 0, len(vals))}
	for i, v := range vals {
		name := v.Name
		if i < len(t.names) {
			name = t.names[i]
		}
		switch {
		case v.IsNull:
			row.values = append(row.values, rowValue{name: name})
		case v.Kind == native.KindLong, v.Kind == native.KindAutoInc:
			row.values = append(row.values, rowValue{name: name, value: v.Long})
		case v.Kind == native.KindShort:
			row.values = append(row.values, rowValue{name: name, value: v.Short})
		case v.Kind == native.KindNumber:
			row.values = append(row.values, rowValue{name: name, value: v.Number})
		case v.Kind == native.KindLogical:
			row.values = append(row.values, rowValue{name: name, value: v.Logical})
		case v.Kind == native.KindAlpha:
			s, err := t.data.decode(v.Alpha)
			if err != nil {
				return Row{}, fmt.Errorf("record %d: field %q: %w", index, name, err)
			}
			row.values = append(row.values, rowValue{name: name, value: s})
		default:
			return Row{}, fmt.Errorf("read record %d: field %q has type %s: %w", index, name, v.Kind, ErrUnsupported)
		}
	}
	return row, nil
}
