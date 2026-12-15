package main

import (
	"errors"
)

// This file rewrites the frame cropping fields of an H.264 SPS (ITU-T H.264
// section 7.3.2.1.1). The Raspberry Pi camera (bcm2835-v4l2) outputs a
// bright column on the right edge of every frame - it is already present in
// raw YUV captures, so it comes from the ISP, not the encoder. Increasing
// frame_crop_right_offset makes decoders drop those pixels without
// re-encoding anything.

var errUnsupportedSPS = errors.New("unsupported SPS")

type bitReader struct {
	b   []byte
	pos int // bit position
}

func (r *bitReader) bit() (uint32, error) {
	if r.pos >= len(r.b)*8 {
		return 0, errUnsupportedSPS
	}
	v := (r.b[r.pos/8] >> (7 - uint(r.pos%8))) & 1
	r.pos++
	return uint32(v), nil
}

func (r *bitReader) bits(n int) (uint32, error) {
	var v uint32
	for i := 0; i < n; i++ {
		b, err := r.bit()
		if err != nil {
			return 0, err
		}
		v = v<<1 | b
	}
	return v, nil
}

func (r *bitReader) ue() (uint32, error) {
	zeros := 0
	for {
		b, err := r.bit()
		if err != nil {
			return 0, err
		}
		if b == 1 {
			break
		}
		zeros++
		if zeros > 31 {
			return 0, errUnsupportedSPS
		}
	}
	rest, err := r.bits(zeros)
	if err != nil {
		return 0, err
	}
	return (1<<uint(zeros) - 1) + rest, nil
}

func (r *bitReader) se() error { _, err := r.ue(); return err }

type bitWriter struct {
	b    []byte
	nbit int
}

func (w *bitWriter) bit(v uint32) {
	if w.nbit%8 == 0 {
		w.b = append(w.b, 0)
	}
	if v&1 == 1 {
		w.b[len(w.b)-1] |= 1 << (7 - uint(w.nbit%8))
	}
	w.nbit++
}

func (w *bitWriter) bits(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		w.bit(v >> uint(i))
	}
}

func (w *bitWriter) ue(v uint32) {
	v++
	n := 0
	for t := v; t > 1; t >>= 1 {
		n++
	}
	w.bits(0, n)
	w.bits(v, n+1)
}

// unescapeRBSP removes emulation prevention bytes (00 00 03 -> 00 00).
func unescapeRBSP(b []byte) []byte {
	out := make([]byte, 0, len(b))
	zeros := 0
	for _, c := range b {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

// escapeRBSP inserts emulation prevention bytes.
func escapeRBSP(b []byte) []byte {
	out := make([]byte, 0, len(b)+4)
	zeros := 0
	for _, c := range b {
		if zeros >= 2 && c <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

// cropSPSRight returns a copy of the SPS NAL unit (including its one-byte
// header, without start code) whose decoded picture is cropped by at least
// px additional pixels on the right.
func cropSPSRight(nal []byte, px int) ([]byte, error) {
	if px <= 0 {
		return nal, nil
	}
	if len(nal) < 4 || nal[0]&0x1f != nalSPS {
		return nil, errUnsupportedSPS
	}
	rbsp := unescapeRBSP(nal[1:])
	r := &bitReader{b: rbsp}

	// Copy everything up to frame_cropping_flag verbatim; only parse
	// enough to know where it is.
	profileIdc, _ := r.bits(8)
	if _, err := r.bits(16); err != nil { // constraint flags + level_idc
		return nil, err
	}
	if _, err := r.ue(); err != nil { // seq_parameter_set_id
		return nil, err
	}
	chromaFormatIdc := uint32(1)
	switch profileIdc {
	case 100, 110, 122, 244, 44, 83, 86, 118, 128, 138, 139, 134, 135:
		var err error
		if chromaFormatIdc, err = r.ue(); err != nil {
			return nil, err
		}
		if chromaFormatIdc == 3 {
			if _, err := r.bit(); err != nil { // separate_colour_plane_flag
				return nil, err
			}
		}
		for i := 0; i < 2; i++ { // bit_depth_luma/chroma_minus8
			if _, err := r.ue(); err != nil {
				return nil, err
			}
		}
		if _, err := r.bit(); err != nil { // qpprime_y_zero_transform_bypass_flag
			return nil, err
		}
		scaling, err := r.bit()
		if err != nil {
			return nil, err
		}
		if scaling == 1 {
			return nil, errUnsupportedSPS // scaling lists not needed for our encoder
		}
	}
	if _, err := r.ue(); err != nil { // log2_max_frame_num_minus4
		return nil, err
	}
	pocType, err := r.ue()
	if err != nil {
		return nil, err
	}
	switch pocType {
	case 0:
		if _, err := r.ue(); err != nil {
			return nil, err
		}
	case 1:
		if _, err := r.bit(); err != nil {
			return nil, err
		}
		if err := r.se(); err != nil {
			return nil, err
		}
		if err := r.se(); err != nil {
			return nil, err
		}
		n, err := r.ue()
		if err != nil || n > 255 {
			return nil, errUnsupportedSPS
		}
		for i := uint32(0); i < n; i++ {
			if err := r.se(); err != nil {
				return nil, err
			}
		}
	}
	if _, err := r.ue(); err != nil { // max_num_ref_frames
		return nil, err
	}
	if _, err := r.bit(); err != nil { // gaps_in_frame_num_value_allowed_flag
		return nil, err
	}
	if _, err := r.ue(); err != nil { // pic_width_in_mbs_minus1
		return nil, err
	}
	if _, err := r.ue(); err != nil { // pic_height_in_map_units_minus1
		return nil, err
	}
	frameMbsOnly, err := r.bit()
	if err != nil {
		return nil, err
	}
	if frameMbsOnly == 0 {
		if _, err := r.bit(); err != nil {
			return nil, err
		}
	}
	if _, err := r.bit(); err != nil { // direct_8x8_inference_flag
		return nil, err
	}
	prefixBits := r.pos

	var crop [4]uint32 // left, right, top, bottom
	cropFlag, err := r.bit()
	if err != nil {
		return nil, err
	}
	if cropFlag == 1 {
		for i := range crop {
			if crop[i], err = r.ue(); err != nil {
				return nil, err
			}
		}
	}
	suffix := &bitReader{b: rbsp, pos: r.pos}

	cropUnitX := 1
	if chromaFormatIdc == 1 || chromaFormatIdc == 2 {
		cropUnitX = 2
	}
	crop[1] += uint32((px + cropUnitX - 1) / cropUnitX)

	w := &bitWriter{}
	pr := &bitReader{b: rbsp}
	for i := 0; i < prefixBits; i++ {
		b, _ := pr.bit()
		w.bit(b)
	}
	w.bit(1)
	for _, c := range crop {
		w.ue(c)
	}
	// Copy the rest (VUI etc.) up to, but excluding, the RBSP trailing
	// bits, then write fresh trailing bits.
	end := len(rbsp)*8 - 1
	for end >= suffix.pos && (rbsp[end/8]>>(7-uint(end%8)))&1 == 0 {
		end--
	}
	for suffix.pos < end {
		b, _ := suffix.bit()
		w.bit(b)
	}
	w.bit(1)
	for w.nbit%8 != 0 {
		w.bit(0)
	}

	return append([]byte{nal[0]}, escapeRBSP(w.b)...), nil
}
