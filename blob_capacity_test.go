package gopxlib

import (
	"math"
	"testing"
)

// Exercise the full on-disk integer range without allocating payload buffers.
func TestBlobType2BlockCapacity(t *testing.T) {
	for _, tc := range []struct {
		size   uint32
		blocks uint16
		fits   bool
	}{
		{1, 0, false},
		{4087, 1, true},
		{4088, 1, false},
		{4088, 2, true},
		{math.MaxUint16*4096 - 9, math.MaxUint16, true},
		{math.MaxUint16*4096 - 8, math.MaxUint16, false},
		{math.MaxUint32, math.MaxUint16, false},
	} {
		err := checkType2Size(tc.size, tc.blocks)
		if (err == nil) != tc.fits {
			t.Errorf("size=%d blocks=%d: %v, want fits=%t", tc.size, tc.blocks, err, tc.fits)
		}
	}
}
