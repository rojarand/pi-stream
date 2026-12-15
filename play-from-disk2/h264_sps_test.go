package main

import (
	"bytes"
	"encoding/hex"
	"testing"
	"time"
)

// SPS emitted by the Raspberry Pi camera (bcm2835-v4l2) for 800x600
// Constrained Baseline level 3.1.
const piSPS800x600 = "2742c01f95a03204df9601e244d4"

// spsSize decodes the cropped picture size of a Baseline SPS.
func spsSize(t *testing.T, nal []byte) (int, int) {
	t.Helper()
	r := &bitReader{b: unescapeRBSP(nal[1:])}
	must := func(v uint32, err error) uint32 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if p := must(r.bits(8)); p != 66 {
		t.Fatalf("test helper only supports baseline, got profile %d", p)
	}
	must(r.bits(16))
	must(r.ue())
	must(r.ue())
	if must(r.ue()) == 0 {
		must(r.ue())
	}
	must(r.ue())
	must(r.bit())
	w := int(must(r.ue())+1) * 16
	h := int(must(r.ue())+1) * 16
	frameMbsOnly := must(r.bit())
	if frameMbsOnly == 0 {
		must(r.bit())
		h *= 2
	}
	must(r.bit())
	if must(r.bit()) == 1 {
		l, rt, tp, b := must(r.ue()), must(r.ue()), must(r.ue()), must(r.ue())
		w -= 2 * int(l+rt)
		h -= 2 * (2 - int(frameMbsOnly)) * int(tp+b)
	}
	return w, h
}

func TestCropSPSRight(t *testing.T) {
	sps, _ := hex.DecodeString(piSPS800x600)

	if w, h := spsSize(t, sps); w != 800 || h != 600 {
		t.Fatalf("fixture decodes to %dx%d, want 800x600", w, h)
	}

	cropped, err := cropSPSRight(sps, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("cropped SPS: %x", cropped)
	if w, h := spsSize(t, cropped); w != 798 || h != 600 {
		t.Fatalf("cropped SPS decodes to %dx%d, want 798x600", w, h)
	}

	// Cropping an already cropped SPS adds to the existing offset and
	// keeps the remainder (VUI) intact.
	twice, err := cropSPSRight(cropped, 2)
	if err != nil {
		t.Fatal(err)
	}
	once, err := cropSPSRight(sps, 4)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(twice, once) {
		t.Fatalf("crop(crop(sps,2),2)=%x != crop(sps,4)=%x", twice, once)
	}

	// Odd pixel counts round up to the 4:2:0 crop unit of 2.
	odd, _ := cropSPSRight(sps, 1)
	if !bytes.Equal(odd, cropped) {
		t.Fatalf("crop 1px should equal crop 2px")
	}

	if same, _ := cropSPSRight(sps, 0); !bytes.Equal(same, sps) {
		t.Fatalf("crop 0 must not change the SPS")
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	in := []byte{0, 0, 0, 0, 0, 1, 0, 0, 2, 0, 0, 3, 5}
	esc := escapeRBSP(in)
	if bytes.Contains(esc, []byte{0, 0, 0}) || bytes.Contains(esc, []byte{0, 0, 1}) || bytes.Contains(esc, []byte{0, 0, 2}) {
		t.Fatalf("escaped stream contains a start code pattern: %x", esc)
	}
	if out := unescapeRBSP(esc); !bytes.Equal(out, in) {
		t.Fatalf("round trip %x -> %x -> %x", in, esc, out)
	}
}

func TestSplitAndJoinNALs(t *testing.T) {
	buf := []byte{0, 0, 0, 1, 0x67, 1, 2, 0, 0, 1, 0x68, 3, 0, 0, 0, 1, 0x65, 4, 5}
	nals := splitNALs(buf)
	if len(nals) != 3 || nals[0][0] != 0x67 || nals[1][0] != 0x68 || nals[2][0] != 0x65 {
		t.Fatalf("unexpected NALs: %x", nals)
	}
	if !bytes.Equal(splitNALs(joinNALs(nals))[2], nals[2]) {
		t.Fatal("join/split round trip failed")
	}
}

func TestAssembleMergesParameterSetsAndCrops(t *testing.T) {
	sps, _ := hex.DecodeString(piSPS800x600)
	pps := []byte{0x28, 0xce, 0x1f, 0x20}
	vc := &VideoCapture{cfg: CaptureConfig{CropRight: 2}}
	now := time.Now()

	// A parameter-set-only buffer is held back ...
	if _, ok := vc.assemble(joinNALs([][]byte{sps, pps}), now); ok {
		t.Fatal("parameter sets alone must not produce a frame")
	}
	// ... and merged into the following IDR.
	f, ok := vc.assemble(joinNALs([][]byte{{0x65, 0x88, 0x80}}), now)
	if !ok || !f.IsKeyFrame || !f.HasParams {
		t.Fatalf("expected a keyframe with parameter sets, got %+v", f)
	}
	nals := splitNALs(f.Data)
	if len(nals) != 3 {
		t.Fatalf("expected SPS, PPS, IDR; got %d NALs", len(nals))
	}
	if w, _ := spsSize(t, nals[0]); w != 798 {
		t.Fatalf("SPS in frame not cropped, width %d", w)
	}

	// A later IDR without parameter sets gets the cached (cropped) ones.
	f, _ = vc.assemble(joinNALs([][]byte{{0x65, 0x88, 0x84}}), now)
	nals = splitNALs(f.Data)
	if !f.HasParams || len(nals) != 3 {
		t.Fatalf("expected cached parameter sets to be prepended, got %d NALs", len(nals))
	}
	if w, _ := spsSize(t, nals[0]); w != 798 {
		t.Fatalf("cached SPS not cropped, width %d", w)
	}

	// P-frames pass through unchanged.
	p := joinNALs([][]byte{{0x41, 0x9a, 0x02}})
	f, _ = vc.assemble(p, now)
	if f.IsKeyFrame || !bytes.Equal(f.Data, p) {
		t.Fatalf("P-frame modified: %x", f.Data)
	}
}
