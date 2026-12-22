package device

import "math"

// boost is f times gain, limited to 16 bits, in buf's memory. With a gain of 1 it is f itself.
func boost(buf, f []int16, gain int32) []int16 {
	if gain == 1 {
		return f
	}
	buf = buf[:0]
	for _, v := range f {
		buf = append(buf, int16(min(max(int32(v)*gain, math.MinInt16), math.MaxInt16)))
	}
	return buf
}
