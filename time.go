package gopxlib

import (
	"errors"
	"math"
	"time"
)

// The supported temporal range for S07 is proleptic Gregorian years
// 0001-01-01 through 9999-12-31, in whole milliseconds. This is the
// boundary of support for this stage, not a universal limit of Paradox.
const (
	minDayNumber = 1       // 0001-01-01
	maxDayNumber = 3652059 // 9999-12-31
	millisPerDay = 86400000
	minTimestamp = millisPerDay    // 0001-01-01T00:00:00
	maxTimestamp = 315537984000000 // exclusive: one past 9999-12-31T23:59:59.999
)

// Sentinel reasons for invalid temporal values. They carry no record
// content; row.go adds the record index and field name.
var (
	errTemporalRange     = errors.New("value is outside the supported range")
	errTemporalFraction  = errors.New("value is not a whole number of milliseconds")
	errTemporalNotNumber = errors.New("value is not a finite number")
)

// dayToDate converts a one-based day number (1 = 0001-01-01) to the UTC
// midnight of that calendar day. The day range is checked before any
// arithmetic so out-of-range input is reported, never normalized.
func dayToDate(day int64) (time.Time, error) {
	if day < minDayNumber || day > maxDayNumber {
		return time.Time{}, errTemporalRange
	}
	return time.Time{}.AddDate(0, 0, int(day)-1), nil
}

// dateFromDay decodes a Date field: a one-based day number.
func dateFromDay(day int32) (time.Time, error) {
	return dayToDate(int64(day))
}

// timeFromMillis decodes a Time field: whole milliseconds past midnight.
func timeFromMillis(ms int32) (time.Duration, error) {
	if ms < 0 || ms >= millisPerDay {
		return 0, errTemporalRange
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// timeFromStamp decodes a Timestamp field: an independent count of whole
// milliseconds from 0001-01-01T00:00:00, encoded as day*86400000+msOfDay.
func timeFromStamp(stamp float64) (time.Time, error) {
	if math.IsNaN(stamp) || math.IsInf(stamp, 0) {
		return time.Time{}, errTemporalNotNumber
	}
	if stamp != math.Trunc(stamp) {
		return time.Time{}, errTemporalFraction
	}
	if stamp < minTimestamp || stamp >= maxTimestamp {
		return time.Time{}, errTemporalRange
	}
	total := int64(stamp)
	t, err := dayToDate(total / millisPerDay)
	if err != nil {
		return time.Time{}, err
	}
	return t.Add(time.Duration(total%millisPerDay) * time.Millisecond), nil
}
