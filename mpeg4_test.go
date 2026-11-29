package mpeg4

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/gen2brain/mpeg4/avi"
)

func readFrameMD5(t *testing.T, path string) []string {
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := sc.Text(); l != "" && !strings.HasPrefix(l, "#") {
			lines = append(lines, l)
		}
	}

	return lines
}

type headerSummary struct {
	vol    *vol
	quirks quirks
	vops   int
	coded  int
	types  [4]int
}

func walkHeaders(data []byte, fourcc string) (headerSummary, error) {
	s := newHeaderState(fourcc)
	var sum headerSummary
	for _, u := range splitUnits(data) {
		p, _, err := s.unit(u)
		if err != nil {
			return sum, err
		}
		if p != nil {
			sum.vops++
			if p.coded {
				sum.coded++
				sum.types[p.codingType]++
			}
		}
	}
	sum.vol, sum.quirks = s.vol, s.quirks

	return sum, nil
}

func TestHeaders(t *testing.T) {
	check := map[string]func(*vol, quirks) bool{
		"sp_qcif":       func(v *vol, q quirks) bool { return !v.quantType && !v.interlaced && q.lavcBuild > 0 && !q.xvidIDCT() },
		"sp_4mv":        func(v *vol, q quirks) bool { return v.width == 176 && v.height == 144 },
		"sp_dp":         func(v *vol, q quirks) bool { return v.partitioned && !v.resyncDisable },
		"iso_rvlc":      func(v *vol, q quirks) bool { return v.partitioned && v.rvlc && !v.hasControl },
		"iso_dcthr":     func(v *vol, q quirks) bool { return !v.partitioned },
		"iso_dcthr_p2":  func(v *vol, q quirks) bool { return !v.partitioned },
		"iso_dcthr_cp":  func(v *vol, q quirks) bool { return !v.partitioned },
		"iso_dcthr_dp":  func(v *vol, q quirks) bool { return v.partitioned && v.rvlc },
		"iso_dcthr_dp1": func(v *vol, q quirks) bool { return v.partitioned && v.rvlc },
		"iso_dcthr_dpp": func(v *vol, q quirks) bool { return v.partitioned && v.rvlc },
		"sp_resync":     func(v *vol, q quirks) bool { return !v.partitioned && !v.resyncDisable },
		"sp_odd":        func(v *vol, q quirks) bool { return v.width == 200 && v.height == 150 },
		"asp_b":         func(v *vol, q quirks) bool { return !v.lowDelay },
		"asp_bpkt":      func(v *vol, q quirks) bool { return !v.lowDelay && !v.resyncDisable && v.timeRes == 5 },
		"asp_qpel":      func(v *vol, q quirks) bool { return v.quarterSample },
		"asp_mpegquant": func(v *vol, q quirks) bool { return v.quantType },
		"asp_ilace":     func(v *vol, q quirks) bool { return v.interlaced && v.width == 352 },
		"asp_iltff":     func(v *vol, q quirks) bool { return v.interlaced && v.quarterSample },
		"xvid_gmc":      func(v *vol, q quirks) bool { return v.sprite == spriteGMC && q.xvidBuild > 0 && q.xvidIDCT() },
		"xvid_qpel":     func(v *vol, q quirks) bool { return v.quarterSample && q.xvidBuild > 0 },
		"xvid_packed":   func(v *vol, q quirks) bool { return q.xvidBuild > 0 },
		"xvid_odd":      func(v *vol, q quirks) bool { return v.width == 200 && v.height == 150 && q.xvidBuild > 0 },
	}
	files, _ := filepath.Glob("testdata/*.m4v")
	if len(files) != len(check) {
		t.Fatalf("%d streams in testdata, want %d", len(files), len(check))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".m4v")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := walkHeaders(data, "")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if sum.vol == nil || !check[name](sum.vol, sum.quirks) {
			t.Errorf("%s: unexpected VOL %+v, quirks %+v", name, sum.vol, sum.quirks)
		}
		if frames := len(readFrameMD5(t, strings.TrimSuffix(file, ".m4v")+".framemd5")); sum.coded != frames {
			t.Errorf("%s: %d coded VOPs (%d total, types %v), reference has %d frames", name, sum.coded, sum.vops, sum.types, frames)
		}
		t.Logf("%s: %dx%d types I/P/B/S %v quirks %+v", name, sum.vol.width, sum.vol.height, sum.types, sum.quirks)
	}
	widths := map[string]int{"sh_qcif": 176, "sh_gob": 176, "sh_4cif": 704, "sh_sqcif": 128}
	files, _ = filepath.Glob("testdata/*.h263")
	if len(files) != len(widths) {
		t.Fatalf("%d short-header streams in testdata, want %d", len(files), len(widths))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".h263")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		pics := splitPictures(data)
		for i, b := range pics {
			var br bitReader
			br.init(b)
			_, format, err := parseShortHeader(&br)
			if err != nil || shortFormats[format][0] != widths[name] {
				t.Errorf("%s: picture %d: format %d, %v", name, i, format, err)
				break
			}
		}
		if frames := len(readFrameMD5(t, strings.TrimSuffix(file, ".h263")+".framemd5")); len(pics) != frames {
			t.Errorf("%s: %d pictures, reference has %d frames", name, len(pics), frames)
		}
	}
}

func TestQuirks(t *testing.T) {
	for _, c := range []struct {
		data   string
		fourcc string
		want   quirks
	}{
		{"DivX503b1393p", "", quirks{divxVersion: 503, divxBuild: 1393, divxPacked: true, xvidBuild: -1, lavcBuild: -1}},
		{"DivX501Build413", "", quirks{divxVersion: 501, divxBuild: 413, xvidBuild: -1, lavcBuild: -1}},
		{"XviD0050", "", quirks{divxVersion: -1, divxBuild: -1, xvidBuild: 50, lavcBuild: -1}},
		{"Lavc58.54.100", "", quirks{divxVersion: -1, divxBuild: -1, xvidBuild: -1, lavcBuild: 58<<16 | 54<<8 | 100}},
		{"FFmpeg v0.4.9-pre1 / libavcodec build: 4718", "", quirks{divxVersion: -1, divxBuild: -1, xvidBuild: -1, lavcBuild: 4718}},
		{"FFmpe0.4.8b4680", "", quirks{divxVersion: -1, divxBuild: -1, xvidBuild: -1, lavcBuild: 4680}},
		{"", "XVID", quirks{divxVersion: -1, divxBuild: -1, xvidBuild: 0, lavcBuild: -1}},
		{"DivX503b1393p\x00\x00\x01\xb2XviD0041", "", quirks{divxVersion: -1, divxBuild: -1, divxPacked: true, xvidBuild: 41, lavcBuild: -1}},
	} {
		q := newQuirks()
		for _, part := range strings.Split(c.data, "\x00\x00\x01\xb2") {
			if part != "" {
				q.userData([]byte(part))
			}
		}
		q.fourcc(c.fourcc, &vol{})
		if q != c.want {
			t.Errorf("%q %q: %+v, want %+v", c.data, c.fourcc, q, c.want)
		}
	}
}

type conformanceVector struct {
	Name      string `json:"name"`
	InputFile string `json:"input_file"`
}

func conformanceVectors(t *testing.T) (string, map[string][]string) {
	dir := os.Getenv("CONFORMANCE_DIR")
	if dir == "" {
		t.Skip("CONFORMANCE_DIR not set")
	}
	files := map[string]string{}
	filepath.WalkDir(filepath.Join(dir, "x"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files[d.Name()] = p
		}
		return nil
	})
	suites := map[string][]string{}
	manifests, _ := filepath.Glob(filepath.Join(dir, "fluster", "test_suites", "mpeg4v", "*.json"))
	for _, m := range manifests {
		if strings.Contains(m, "Studio") {
			continue
		}
		data, err := os.ReadFile(m)
		if err != nil {
			t.Fatal(err)
		}
		var suite struct {
			Vectors []conformanceVector `json:"test_vectors"`
		}
		if err := json.Unmarshal(data, &suite); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), "MPEG4_VIDEO-"), ".json")
		for _, v := range suite.Vectors {
			p, ok := files[filepath.Base(v.InputFile)]
			if !ok {
				t.Fatalf("%s: %s not found", name, v.InputFile)
			}
			suites[name] = append(suites[name], p)
		}
	}
	if len(suites) == 0 {
		t.Fatalf("no Fluster manifests under %s", dir)
	}

	return dir, suites
}

func TestConformanceHeaders(t *testing.T) {
	_, suites := conformanceVectors(t)
	names := make([]string, 0, len(suites))
	for n := range suites {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, suite := range names {
		ok, refused, bad := 0, 0, 0
		for _, f := range suites[suite] {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			sum, err := walkHeaders(data, "")
			switch {
			case errors.Is(err, ErrUnsupported):
				refused++
				t.Logf("%s: refused %s", suite, filepath.Base(f))
			case err != nil || sum.vol == nil:
				bad++
				t.Errorf("%s: %s: %v", suite, filepath.Base(f), err)
			default:
				ok++
				t.Logf("%s: ok %-28s %4dx%-4d I/P/B/S %v", suite, filepath.Base(f), sum.vol.width, sum.vol.height, sum.types)
			}
		}
		t.Logf("%s: ok=%d refused=%d bad=%d", suite, ok, refused, bad)
	}
}

func FuzzHeaders(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.m4v")
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data[:min(len(data), 2048)])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		walkHeaders(data, "XVID")
		walkHeaders(data, "")
	})
}

func pictureMD5(p *Picture) string {
	h := md5.New()
	for y := range p.Height {
		h.Write(p.Y[y*p.StrideY : y*p.StrideY+p.Width])
	}
	cw, ch := (p.Width+1)/2, (p.Height+1)/2
	for _, plane := range [][]uint8{p.Cb, p.Cr} {
		for y := range ch {
			h.Write(plane[y*p.StrideC : y*p.StrideC+cw])
		}
	}

	return hex.EncodeToString(h.Sum(nil))
}

func refMD5(line string) string {
	f := strings.Split(line, ",")

	return strings.TrimSpace(f[len(f)-1])
}

func TestIntraFrame(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.m4v")
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".m4v")
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		ref := readFrameMD5(t, strings.TrimSuffix(file, ".m4v")+".framemd5")
		d := NewDecoder("")
		d.idct = idctXvid
		var first *Picture
		for _, u := range splitUnits(data) {
			p, br, err := d.hs.unit(u)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if p != nil && p.coded {
				if _, err := d.decodeVOP(p, br, d.vopTime(p), nil); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				first = d.future.picture()
				break
			}
		}
		if got, want := pictureMD5(first), refMD5(ref[0]); got != want {
			t.Errorf("%s: first frame md5 %s, want %s", name, got, want)
		}
	}
}

func referenceIDCT(in *[64]float64) (out [64]float64) {
	for y := range 8 {
		for x := range 8 {
			var s float64
			for v := range 8 {
				for u := range 8 {
					cu, cv := 1.0, 1.0
					if u == 0 {
						cu = math.Sqrt2 / 2
					}
					if v == 0 {
						cv = math.Sqrt2 / 2
					}
					s += cu * cv * in[v*8+u] * math.Cos(float64(2*x+1)*float64(u)*math.Pi/16) * math.Cos(float64(2*y+1)*float64(v)*math.Pi/16)
				}
			}
			out[y*8+x] = s / 4
		}
	}

	return out
}

func forwardDCT(in *[64]float64) (out [64]float64) {
	for v := range 8 {
		for u := range 8 {
			cu, cv := 1.0, 1.0
			if u == 0 {
				cu = math.Sqrt2 / 2
			}
			if v == 0 {
				cv = math.Sqrt2 / 2
			}
			var s float64
			for y := range 8 {
				for x := range 8 {
					s += in[y*8+x] * math.Cos(float64(2*x+1)*float64(u)*math.Pi/16) * math.Cos(float64(2*y+1)*float64(v)*math.Pi/16)
				}
			}
			out[v*8+u] = cu * cv * s / 4
		}
	}

	return out
}

func TestIslowDC(t *testing.T) {
	for n := range 2 * 4096 {
		dc := int32(n/2 - 2048)
		var got [64]int32
		got[0] = dc
		idctIslow(&got, n&1 == 0)
		row := islow1D([8]int32{dc}, islowConst-islowPass1)
		if dc == 0 || row == [8]int32{} {
			row = [8]int32{}
		}
		for c := range row {
			row[c] = dc << islowPass1
		}
		col := islow1D([8]int32{row[0]}, islowConst+islowPass1+3)
		for k, v := range got {
			if v != col[k/8] {
				t.Fatalf("dc %d: sample %d is %d, want %d", dc, k, v, col[k/8])
			}
		}
	}
}

func TestIDCTAccuracy(t *testing.T) {
	if testing.Short() {
		t.Skip("IEEE 1180 needs 10000 blocks per range")
	}
	rng := rand.New(rand.NewPCG(1180, 1))
	for _, r := range []struct{ l, h int }{{256, 255}, {5, 5}, {300, 300}} {
		for _, sign := range []float64{1, -1} {
			var errSum, sqSum [64]float64
			peak := 0.0
			const n = 10000
			for range n {
				var px [64]float64
				for i := range px {
					px[i] = sign * float64(rng.IntN(r.l+r.h+1)-r.l)
				}
				coef := forwardDCT(&px)
				var in [64]float64
				var blk [64]int32
				for i, c := range coef {
					v := max(-2048, min(2047, math.Round(c)))
					in[i] = v
					blk[i] = int32(v)
				}
				ref := referenceIDCT(&in)
				idctIslow(&blk, false)
				for i := range ref {
					want := max(-256, min(255, math.Round(ref[i])))
					got := max(-256, min(255, float64(blk[i])))
					e := got - want
					errSum[i] += e
					sqSum[i] += e * e
					peak = max(peak, math.Abs(e))
				}
			}
			var mse, me, pmse, pme float64
			for i := range errSum {
				pmse = max(pmse, sqSum[i]/float64(n))
				pme = max(pme, math.Abs(errSum[i]/float64(n)))
				mse += sqSum[i] / n / 64
				me += errSum[i] / n / 64
			}
			if peak > 1 || pmse > 0.06 || mse > 0.02 || pme > 0.015 || math.Abs(me) > 0.0015 {
				t.Errorf("L=%d H=%d sign %v: peak %v pmse %.4f mse %.4f pme %.4f me %.5f", r.l, r.h, sign, peak, pmse, mse, pme, me)
			}
		}
	}
}

func TestConformanceIntra(t *testing.T) {
	dir, suites := conformanceVectors(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	for _, pattern := range []string{"fate/*.h263", "fate/*.m4v", "x/intel/base_*.263"} {
		m, _ := filepath.Glob(filepath.Join(dir, pattern))
		suites["Extra"] = append(suites["Extra"], m...)
	}
	baseline := map[string]int{"SimpleProfile": 2, "AdvancedSimpleProfile": 30, "SimpleScalableProfile": 7, "Extra": 7}
	for _, suite := range []string{"SimpleProfile", "AdvancedSimpleProfile", "SimpleScalableProfile", "Extra"} {
		match, refused, total := 0, 0, 0
		for _, f := range suites[suite] {
			out, err := exec.Command("ffmpeg", "-v", "error", "-threads", "1", "-flags", "+bitexact", "-idct", "xvid", "-i", f, "-frames:v", "1", "-noautoscale", "-f", "framemd5", "-").Output()
			if err != nil {
				continue
			}
			var want string
			for _, l := range strings.Split(string(out), "\n") {
				if l != "" && !strings.HasPrefix(l, "#") {
					want = refMD5(l)
				}
			}
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			pic, err := firstPicture(data)
			if errors.Is(err, ErrUnsupported) {
				refused++
				continue
			}
			total++
			if pic != nil && pictureMD5(pic) == want {
				match++
			} else {
				t.Logf("%s: %s: first frame differs (%v)", suite, filepath.Base(f), err)
			}
		}
		t.Logf("%s: first frame bit-exact %d/%d, refused %d", suite, match, total, refused)
		if match < baseline[suite] {
			t.Errorf("%s: first frame bit-exact %d, baseline %d", suite, match, baseline[suite])
		}
	}
}

func firstPicture(data []byte) (*Picture, error) {
	d := NewDecoder("")
	d.idct = idctXvid
	if isShortHeader(data) {
		for _, b := range splitPictures(data) {
			pics, err := d.Decode(b)
			if len(pics) > 0 || err != nil {
				return first(pics), err
			}
		}
		return first(d.Flush()), nil
	}
	for _, u := range splitUnits(data) {
		p, br, err := d.hs.unit(u)
		if err == nil && p != nil && p.coded {
			if _, err = d.decodeVOP(p, br, d.vopTime(p), nil); err == nil {
				return d.future.picture(), nil
			}
		}
		if err != nil {
			return nil, err
		}
	}

	return nil, nil
}

func first(pics []*Picture) *Picture {
	if len(pics) == 0 {
		return nil
	}

	return pics[0]
}

func FuzzReader(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.m4v")
	h263, _ := filepath.Glob("testdata/*.h263")
	for _, file := range append(files, h263...) {
		if data, err := os.ReadFile(file); err == nil {
			f.Add(data[:min(len(data), 4096)])
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		r := NewReader(iotest.HalfReader(bytes.NewReader(data)))
		for range 1000 {
			if _, _, err := r.Next(); err == io.EOF {
				return
			}
		}
	})
}

func FuzzDecode(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.m4v")
	h263, _ := filepath.Glob("testdata/*.h263")
	for _, file := range append(files, h263...) {
		data, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data[:min(len(data), 4096)])
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		NewDecoder("XVID").Decode(data)
		NewDecoder("").Decode(data)
	})
}

func decodeAllMD5(t *testing.T, data []byte) (out []string, err error) {
	return decodeAllMD5With(t, data, idctXvid)
}

func decodeAllMD5With(t *testing.T, data []byte, idct func(*[64]int32, bool)) (out []string, err error) {
	d := NewDecoder("")
	d.idct = idct
	if isShortHeader(data) {
		for _, b := range splitPictures(data) {
			pics, err := d.Decode(b)
			for _, pic := range pics {
				out = append(out, pictureMD5(pic))
			}
			if err != nil {
				return out, err
			}
		}
		return out, nil
	}
	defer func() {
		for _, pic := range d.Flush() {
			out = append(out, pictureMD5(pic))
		}
	}()
	for _, u := range splitUnits(data) {
		p, br, err := d.hs.unit(u)
		if err != nil {
			return out, err
		}
		if p == nil {
			continue
		}
		t := d.vopTime(p)
		if !p.coded {
			continue
		}
		pics, err := d.decodeVOP(p, br, t, nil)
		for _, pic := range pics {
			out = append(out, pictureMD5(pic))
		}
		if err != nil {
			return out, err
		}
	}

	return out, nil
}

func TestReader(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.m4v")
	h263, _ := filepath.Glob("testdata/*.h263")
	for _, file := range append(files, h263...) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		want, wantErr := decodeAllMD5(t, data)
		for _, wrap := range []func(io.Reader) io.Reader{iotest.OneByteReader, iotest.HalfReader, func(r io.Reader) io.Reader { return r }} {
			r := NewReader(wrap(bytes.NewReader(data)))
			r.dec.idct = idctXvid
			var got []string
			var last time.Duration
			var gotErr error
			for {
				p, at, err := r.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					gotErr = err
					break
				}
				if len(got) > 0 && at <= last {
					t.Errorf("%s: picture %d at %v after %v", file, len(got), at, last)
				}
				last = at
				got = append(got, pictureMD5(p))
			}
			if !slices.Equal(got, want) || (gotErr == nil) != (wantErr == nil) {
				t.Errorf("%s: reader gave %d pictures (%v), decoder %d (%v)", file, len(got), gotErr, len(want), wantErr)
			}
		}
	}
}

func TestReaderTemporalWrap(t *testing.T) {
	data, err := os.ReadFile("testdata/sh_qcif.h263")
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Clone(data)
	for k, pic := range splitPictures(data) {
		tr := (250 + 3*k) & 255
		pic[2] = pic[2]&^3 | byte(tr>>6)
		pic[3] = pic[3]&3 | byte(tr<<2)
	}
	r := NewReader(bytes.NewReader(data))
	for k := 0; ; k++ {
		_, at, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if want := time.Duration(3*k) * 1001 * time.Second / 30000; at != want {
			t.Fatalf("picture %d at %v, want %v", k, at, want)
		}
	}
}

func TestReaderLimit(t *testing.T) {
	stream, err := os.ReadFile("testdata/sp_qcif.m4v")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := decodeAllMD5(t, stream)
	data := append(append([]byte{0, 0, 1, 0xb6}, bytes.Repeat([]byte{0xff}, 1<<20)...), stream...)
	r := NewReader(iotest.HalfReader(bytes.NewReader(data)))
	r.dec.idct = idctXvid
	r.limit = 1 << 16
	var got []string
	errs := 0
	for {
		p, _, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			errs++
			continue
		}
		got = append(got, pictureMD5(p))
		if cap(r.buf) > 1<<18 {
			t.Fatalf("buffer grew to %d bytes with a limit of %d", cap(r.buf), r.limit)
		}
	}
	if errs == 0 || !slices.Equal(got, want) {
		t.Fatalf("%d errors, %d pictures after the oversized chunk, want %d", errs, len(got), len(want))
	}
}

func TestDCOnlyHint(t *testing.T) {
	files, _ := filepath.Glob("testdata/*.m4v")
	h263, _ := filepath.Glob("testdata/*.h263")
	claims := 0
	for _, file := range append(files, h263...) {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		decodeAllMD5With(t, data, func(b *[64]int32, dcOnly bool) {
			if dcOnly {
				claims++
				for i, v := range b[1:] {
					if v != 0 {
						t.Fatalf("%s: block claimed DC only has coefficient %d = %d", file, i+1, v)
					}
				}
			}
			idctXvid(b, dcOnly)
		})
	}
	if claims == 0 {
		t.Fatal("no block was claimed DC only")
	}
}

func TestFrames(t *testing.T) {
	full := map[string]bool{"sp_qcif": true, "sp_4mv": true, "sp_resync": true, "sp_dp": true, "iso_rvlc": true, "iso_dcthr": true, "iso_dcthr_p2": true, "iso_dcthr_cp": true, "iso_dcthr_dp": true, "iso_dcthr_dp1": true, "iso_dcthr_dpp": true, "sp_odd": true, "asp_b": true, "asp_bpkt": true, "asp_mpegquant": true, "asp_qpel": true, "xvid_packed": true, "xvid_qpel": true, "xvid_gmc": true, "asp_ilace": true, "asp_iltff": true, "xvid_odd": true, "sh_qcif": true, "sh_gob": true, "sh_4cif": true, "sh_sqcif": true}
	files, _ := filepath.Glob("testdata/*.m4v")
	h263, _ := filepath.Glob("testdata/*.h263")
	for _, file := range append(files, h263...) {
		name := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		ref := readFrameMD5(t, strings.TrimSuffix(file, filepath.Ext(file))+".framemd5")
		got, err := decodeAllMD5(t, data)
		match := 0
		for match < len(got) && match < len(ref) && got[match] == refMD5(ref[match]) {
			match++
		}
		t.Logf("%-14s %d/%d frames bit-exact (stopped: %v)", name, match, len(ref), err)
		if full[name] && match != len(ref) {
			t.Errorf("%s: %d/%d frames bit-exact, first mismatch at frame %d (%v)", name, match, len(ref), match, err)
		}
	}
}

func TestGridGeneration(t *testing.T) {
	var g predGrid
	var m mvGrid
	g.init(2, 2)
	m.init(1, 1)
	g.gen, m.gen = math.MaxUint32-1, math.MaxUint32-1
	for range 3 {
		g.cells[1].gen, m.cells[1] = g.gen, mvCell{mv{3, 4}, m.gen}
		if g.at(1, 0) == nil {
			t.Fatal("cell written in this packet is unavailable")
		}
		if v, ok := m.at(0, 1); !ok || v != (mv{3, 4}) {
			t.Fatal("vector written in this packet is unavailable")
		}
		g.reset()
		m.reset()
		if g.at(1, 0) != nil {
			t.Fatalf("cell from the previous packet is available at generation %d", g.gen)
		}
		if v, ok := m.at(0, 1); ok || v != (mv{}) {
			t.Fatalf("vector from the previous packet is available at generation %d", m.gen)
		}
		if g.at(0, 0) != nil {
			t.Fatalf("never written cell is available at generation %d", g.gen)
		}
	}
}

func TestMCClip(t *testing.T) {
	pix := make([]uint8, 32*32)
	for i := range pix {
		pix[i] = uint8(i*37 + i/32*11)
	}
	ref := plane{pix, 32, 32, 32, 20, 20, nil, 0}
	for _, c := range []struct {
		qpel bool
		m    mv
	}{{false, mv{17, 19}}, {false, mv{9, -3}}, {true, mv{33, 39}}, {true, mv{18, 5}}} {
		var got, want [64]uint8
		var sc mcScratch
		mc, unit := mcHalf, int32(2)
		if c.qpel {
			mc, unit = mcQpel, 4
		}
		mc(&sc, got[:], 8, &ref, 12, 12, c.m, 8, 8, 0, true)
		x, y := 12+int(c.m.x/unit), 12+int(c.m.y/unit)
		m := c.m
		if x >= 20 {
			x, m.x = 20, 0
		}
		if y >= 20 {
			y, m.y = 20, 0
		}
		mc(&sc, want[:], 8, &ref, x, y, mv{m.x % unit, m.y % unit}, 8, 8, 0, false)
		if got != want {
			t.Errorf("qpel %v mv %v: clipped block differs", c.qpel, c.m)
		}
	}
}

func TestFieldClamp(t *testing.T) {
	pix := make([]uint8, 8*8)
	for i := range pix {
		pix[i] = uint8(i)
	}
	frame := plane{pix, 8, 8, 8, 8, 8, nil, 0}
	for _, c := range []struct {
		parity bool
		x, y   int
		want   int32
	}{{true, 3, -1, 3}, {true, -2, -3, 0}, {false, 5, 4, 7*8 + 5}, {false, 9, 7, 7*8 + 7}, {true, 2, 1, 3*8 + 2}} {
		f := frame.field(c.parity)
		if got := f.fetch(c.x, c.y); got != c.want {
			t.Errorf("parity %v (%d,%d): %d, want %d", c.parity, c.x, c.y, got, c.want)
		}
	}
}

func TestPlaneBlock(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	pix := make([]uint8, 48*40)
	for i := range pix {
		pix[i] = uint8(rng.IntN(256))
	}
	p := plane{pix, 48, 40, 40, 40, 40, nil, 0}
	for range 5000 {
		w, h := 1+rng.IntN(17), 1+rng.IntN(17)
		x, y := rng.IntN(100)-30, rng.IntN(100)-30
		var got [17 * 17]uint8
		p.block(got[:], 17, x, y, w, h)
		for j := range h {
			for i := range w {
				if want := uint8(p.fetch(x+i, y+j)); got[j*17+i] != want {
					t.Fatalf("block %dx%d at (%d,%d): sample (%d,%d) %d, want %d", w, h, x, y, i, j, got[j*17+i], want)
				}
			}
		}
	}
}

func TestMCBPCStuffing(t *testing.T) {
	for _, c := range []struct {
		bits    string
		mcbpc   int
		skipped bool
	}{
		{"0" + "000000001" + "0" + "1", mbInter << 2, false},
		{"0" + "000000001" + "1", 0, true},
		{"0" + "000000001" + "0" + "000000001" + "0" + "00011", mbIntra << 2, false},
	} {
		data := make([]byte, (len(c.bits)+7)/8+4)
		for i, b := range c.bits {
			if b == '1' {
				data[i>>3] |= 0x80 >> (i & 7)
			}
		}
		var br bitReader
		br.init(data)
		mcbpc, skipped, err := readMCBPCP(&br)
		if err != nil || mcbpc != c.mcbpc || skipped != c.skipped || br.pos != len(c.bits) {
			t.Errorf("%s: mcbpc %d skipped %v at bit %d (%v), want %d %v at %d", c.bits, mcbpc, skipped, br.pos, err, c.mcbpc, c.skipped, len(c.bits))
		}
	}
}

func decodeAVIMD5(t *testing.T, path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := avi.Open(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	v := f.Video()
	if v == nil || v.Video == nil {
		t.Fatalf("%s: no video", path)
	}
	d := NewDecoder(v.Video.Compression)
	d.idct = idctXvid
	var out []string
	hash := func(pics []*Picture) {
		for _, p := range pics {
			out = append(out, pictureMD5(p))
		}
	}
	if len(v.Video.Extra) > 0 {
		pics, err := d.Decode(v.Video.Extra)
		if hash(pics); err != nil {
			return out, err
		}
	}
	var buf []byte
	for i := range v.Len() {
		smp, err := v.ReadSample(i, buf)
		if err != nil {
			return out, err
		}
		buf = smp.Data
		pics, err := d.Decode(smp.Data)
		if hash(pics); err != nil {
			return out, err
		}
	}
	hash(d.Flush())

	return out, nil
}

func TestAVIFrames(t *testing.T) {
	files, _ := filepath.Glob("avi/testdata/*.avi")
	refs := map[string][]string{}
	for _, f := range files {
		for _, l := range readFrameMD5(t, strings.TrimSuffix(f, ".avi")+".framemd5") {
			refs[f] = append(refs[f], refMD5(l))
		}
	}
	if dir := os.Getenv("CONFORMANCE_DIR"); dir != "" {
		fate, _ := filepath.Glob(filepath.Join(dir, "fate", "*.avi"))
		for _, f := range fate {
			es := filepath.Join(t.TempDir(), "es.m4v")
			if err := exec.Command("ffmpeg", "-v", "error", "-i", f, "-map", "0:v", "-c", "copy", "-f", "m4v", es).Run(); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			out, err := exec.Command("ffmpeg", "-v", "error", "-threads", "1", "-flags", "+bitexact", "-idct", "xvid", "-i", es, "-fps_mode", "passthrough", "-noautoscale", "-f", "framemd5", "-").Output()
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			for _, l := range strings.Split(string(out), "\n") {
				if l != "" && !strings.HasPrefix(l, "#") {
					refs[f] = append(refs[f], refMD5(l))
				}
			}
			files = append(files, f)
		}
	}
	for _, f := range files {
		got, err := decodeAVIMD5(t, f)
		match := 0
		for match < len(got) && match < len(refs[f]) && got[match] == refs[f][match] {
			match++
		}
		t.Logf("%s: %d/%d frames bit-exact (stopped: %v)", filepath.Base(f), match, len(refs[f]), err)
		if err != nil || match != len(refs[f]) || len(got) != len(refs[f]) {
			t.Errorf("%s: %d/%d frames bit-exact, %d decoded, %v", f, match, len(refs[f]), len(got), err)
		}
	}
}

func TestVideo(t *testing.T) {
	cases := []struct {
		path  string
		slots []int
	}{
		{"avi/testdata/b_pcm.avi", nil},
		{"avi/testdata/mp3.avi", []int{0, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}},
	}
	if dir := os.Getenv("CONFORMANCE_DIR"); dir != "" {
		cases = append(cases, struct {
			path  string
			slots []int
		}{filepath.Join(dir, "fate", "packed_bframes.avi"), nil})
	}
	for _, c := range cases {
		want, err := decodeAVIMD5(t, c.path)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatal(err)
		}
		f, err := avi.Open(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		s := f.Video()
		v, err := NewVideo(s, s.Video.Compression)
		if err != nil {
			t.Fatal(err)
		}
		v.Decoder.idct = idctXvid
		var times []time.Duration
		for k := 0; ; k++ {
			p, at, err := v.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s: picture %d: %v", c.path, k, err)
			}
			if k >= len(want) || pictureMD5(p) != want[k] {
				t.Fatalf("%s: picture %d differs from the decoder's", c.path, k)
			}
			times = append(times, at)
		}
		if len(times) != len(want) {
			t.Fatalf("%s: %d pictures, want %d", c.path, len(times), len(want))
		}
		for k, at := range times {
			slot := k
			if c.slots != nil {
				slot = c.slots[k]
			}
			if at != s.Time(int64(s.Start)+int64(slot)) {
				t.Errorf("%s: picture %d at %v, want slot %d", c.path, k, at, slot)
			}
		}
		key := -1
		for i := s.Len() - 1; i > 0 && key < 0; i-- {
			if _, k := s.SampleTime(i); k {
				key = i
			}
		}
		if key < 0 {
			continue
		}
		at, _ := s.SampleTime(key)
		if err := v.Seek(at); err != nil {
			t.Fatal(err)
		}
		p, got, err := v.Next()
		if err != nil || got < at {
			t.Fatalf("%s: after seek to %v: %v at %v", c.path, at, err, got)
		}
		if idx := slices.Index(times, got); idx < 0 || pictureMD5(p) != want[idx] {
			t.Errorf("%s: picture at %v after seek to %v differs", c.path, got, at)
		}
		t.Logf("%s: %d pictures, seek to %v shows %v", c.path, len(times), at, got)
	}
	if _, err := NewVideo(nil, "div3"); err != ErrUnsupported {
		t.Errorf("DIV3: %v", err)
	}
}

func TestTimeBitsRecovery(t *testing.T) {
	data, err := os.ReadFile("testdata/sp_qcif.m4v")
	if err != nil {
		t.Fatal(err)
	}
	data = slices.Clone(data)
	patched := 0
	for _, u := range splitUnits(data) {
		if u.code < 0x20 || u.code > 0x2f {
			continue
		}
		var br bitReader
		br.init(u.data)
		for o := 1; o+17 <= len(u.data)*8; o++ {
			br.pos = o - 1
			if br.read(18) != 1<<17|25<<1|1 {
				continue
			}
			for k := range 16 {
				bit := byte(5>>(15-k)&1) << (7 - (o+k)&7)
				u.data[(o+k)>>3] = u.data[(o+k)>>3]&^(1<<(7-(o+k)&7)) | bit
			}
			patched++
			break
		}
	}
	if patched == 0 {
		t.Fatal("no VOL time resolution found")
	}
	ref := readFrameMD5(t, "testdata/sp_qcif.framemd5")
	got, err := decodeAllMD5(t, data)
	if err != nil || len(got) != len(ref) {
		t.Fatalf("%d/%d frames: %v", len(got), len(ref), err)
	}
	for i := range got {
		if got[i] != refMD5(ref[i]) {
			t.Fatalf("frame %d differs", i)
		}
	}
}

var referenceOracle = map[string]float64{"vcon-asp5L0.bits": 88, "vcon-asp14L1.bits": 56.1}

func vmdecPSNR(t *testing.T, dir, file string, data []byte) (float64, error) {
	sum, err := walkHeaders(data, "")
	if err != nil {
		return 0, err
	}
	base := filepath.Join(t.TempDir(), "vm")
	vmdec := filepath.Join(dir, "fluster", "contrib", "MPEG-4_video_refSoft", "b", "vm_dec")
	if err := exec.Command(vmdec, file, base, strconv.Itoa(sum.vol.width), strconv.Itoa(sum.vol.height)).Run(); err != nil {
		return 0, err
	}
	ref, err := os.ReadFile(base + ".yuv")
	if err != nil {
		return 0, err
	}
	d := NewDecoder("")
	var got []byte
	add := func(pics []*Picture) {
		for _, p := range pics {
			for y := range p.Height {
				got = append(got, p.Y[y*p.StrideY:y*p.StrideY+p.Width]...)
			}
			for _, pl := range [][]uint8{p.Cb, p.Cr} {
				for y := range (p.Height + 1) / 2 {
					got = append(got, pl[y*p.StrideC:y*p.StrideC+(p.Width+1)/2]...)
				}
			}
		}
	}
	for _, u := range splitUnits(data) {
		p, br, err := d.hs.unit(u)
		if err != nil {
			return 0, err
		}
		if p == nil {
			continue
		}
		tm := d.vopTime(p)
		if !p.coded {
			continue
		}
		pics, err := d.decodeVOP(p, br, tm, nil)
		add(pics)
		if err != nil {
			return 0, err
		}
	}
	add(d.Flush())
	if len(got) != len(ref) {
		return 0, fmt.Errorf("%d bytes, vm_dec %d", len(got), len(ref))
	}
	var se float64
	for i := range got {
		e := float64(got[i]) - float64(ref[i])
		se += e * e
	}
	if se == 0 {
		return 99, nil
	}

	return 10 * math.Log10(255*255*float64(len(got))/se), nil
}

func TestReferenceDecoder(t *testing.T) {
	dir := os.Getenv("CONFORMANCE_DIR")
	vmdec := filepath.Join(dir, "fluster", "contrib", "MPEG-4_video_refSoft", "b", "vm_dec")
	if _, err := os.Stat(vmdec); dir == "" || err != nil {
		t.Skip("vm_dec not available")
	}
	files, _ := filepath.Glob("testdata/iso_dcthr*.m4v")
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		base := filepath.Join(t.TempDir(), "vm")
		if err := exec.Command(vmdec, f, base, "176", "144").Run(); err != nil {
			t.Fatal(err)
		}
		ref, err := os.ReadFile(base + ".yuv")
		if err != nil {
			t.Fatal(err)
		}
		d := NewDecoder("")
		var got [][]byte
		type shown struct {
			time int64
			b    bool
		}
		var order []shown
		add := func(pics []*Picture) {
			for _, p := range pics {
				var buf []byte
				for y := range p.Height {
					buf = append(buf, p.Y[y*p.StrideY:y*p.StrideY+p.Width]...)
				}
				for _, pl := range [][]uint8{p.Cb, p.Cr} {
					for y := range p.Height / 2 {
						buf = append(buf, pl[y*p.StrideC:y*p.StrideC+p.Width/2]...)
					}
				}
				got = append(got, buf)
			}
		}
		for _, u := range splitUnits(data) {
			p, br, err := d.hs.unit(u)
			if err != nil {
				t.Fatal(err)
			}
			if p == nil {
				continue
			}
			tm := d.vopTime(p)
			if !p.coded {
				continue
			}
			order = append(order, shown{tm, p.codingType == vopB})
			pics, err := d.decodeVOP(p, br, tm, nil)
			if err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			add(pics)
		}
		add(d.Flush())
		sort.Slice(order, func(i, j int) bool { return order[i].time < order[j].time })
		fs := 176 * 144 * 3 / 2
		if len(got) != len(order) || len(ref) != len(got)*fs {
			t.Fatalf("%s: %d pictures, %d VOPs, vm_dec %d bytes", f, len(got), len(order), len(ref))
		}
		for i, g := range got {
			var se float64
			for k, v := range g {
				e := float64(v) - float64(ref[i*fs+k])
				se += e * e
			}
			db := 99.0
			if se > 0 {
				db = 10 * math.Log10(255*255*float64(fs)/se)
			}
			if !order[i].b && db < 65 {
				t.Errorf("%s: frame %d %.1f dB vs vm_dec", f, i, db)
			}
		}
	}
}

func TestConformanceFrames(t *testing.T) {
	dir, suites := conformanceVectors(t)
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not on PATH")
	}
	for _, pattern := range []string{"fate/*.h263", "fate/*.m4v", "x/intel/base_*.263"} {
		m, _ := filepath.Glob(filepath.Join(dir, pattern))
		suites["Extra"] = append(suites["Extra"], m...)
	}
	baseline := map[string]int{"SimpleProfile": 2, "AdvancedSimpleProfile": 30, "SimpleScalableProfile": 7, "Extra": 7}
	for _, suite := range []string{"SimpleProfile", "AdvancedSimpleProfile", "SimpleScalableProfile", "Extra"} {
		full, streams := 0, 0
		for _, f := range suites[suite] {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if floor, ok := referenceOracle[filepath.Base(f)]; ok {
				streams++
				db, err := vmdecPSNR(t, dir, f, data)
				if err == nil && db >= floor {
					full++
				}
				t.Logf("%s: %-24s %.2f dB vs vm_dec (%v)", suite, filepath.Base(f), db, err)
				continue
			}
			out, err := exec.Command("ffmpeg", "-v", "error", "-threads", "1", "-flags", "+bitexact", "-idct", "xvid", "-i", f, "-fps_mode", "passthrough", "-noautoscale", "-f", "framemd5", "-").Output()
			if err != nil {
				continue
			}
			var ref []string
			for _, l := range strings.Split(string(out), "\n") {
				if l != "" && !strings.HasPrefix(l, "#") {
					ref = append(ref, refMD5(l))
				}
			}
			got, derr := decodeAllMD5(t, data)
			match := 0
			for match < len(got) && match < len(ref) && got[match] == ref[match] {
				match++
			}
			streams++
			if match == len(ref) && derr == nil {
				full++
			}
			t.Logf("%s: %-24s %4d/%-4d bit-exact (stopped: %v)", suite, filepath.Base(f), match, len(ref), derr)
		}
		t.Logf("%s: %d/%d streams fully bit-exact", suite, full, streams)
		if full < baseline[suite] {
			t.Errorf("%s: %d streams fully bit-exact, baseline %d", suite, full, baseline[suite])
		}
	}
}

func BenchmarkDecode(b *testing.B) {
	path := os.Getenv("MPEG4_BENCH")
	if path == "" {
		b.Skip("MPEG4_BENCH not set")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		b.Fatal(err)
	}
	units := splitUnits(data)
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	frames := 0
	for b.Loop() {
		d := NewDecoder("")
		for _, u := range units {
			p, br, err := d.hs.unit(u)
			if err != nil {
				b.Fatal(err)
			}
			if p == nil {
				continue
			}
			t := d.vopTime(p)
			if !p.coded {
				continue
			}
			pics, err := d.decodeVOP(p, br, t, nil)
			if err != nil {
				b.Fatal(err)
			}
			frames += len(pics)
		}
		frames += len(d.Flush())
	}
	b.ReportMetric(float64(frames)/b.Elapsed().Seconds(), "fps")
}

func eachDSP(t *testing.T, f func(t *testing.T)) {
	defer func() {
		dspGo()
		if len(dspSets) > 0 {
			dspSets[len(dspSets)-1].set()
		}
	}()
	for _, s := range dspSets {
		t.Run(s.name, func(t *testing.T) {
			dspGo()
			s.set()
			f(t)
		})
	}
}

func idctBlocks(rng *rand.Rand, n int) [][64]int32 {
	var out [][64]int32
	for k := range n {
		var b [64]int32
		switch k % 7 {
		case 0:
			for i := range b {
				b[i] = 2047
				if (i+k)&1 != 0 {
					b[i] = -2048
				}
			}
		case 1:
			b[rng.IntN(64)] = int32(rng.IntN(4096) - 2048)
			b[0] = int32(rng.IntN(4096) - 2048)
		case 2:
			for range 1 + rng.IntN(6) {
				b[rng.IntN(64)] = int32(rng.IntN(4096) - 2048)
			}
		case 3:
			for r := range 8 {
				b[r*8] = int32(rng.IntN(65) - 32)
				if rng.IntN(2) == 0 {
					b[r*8+1+rng.IntN(7)] = int32(rng.IntN(65) - 32)
				}
			}
		default:
			for i := range b {
				b[i] = int32(rng.IntN(4096) - 2048)
			}
		}
		out = append(out, b)
	}

	return out
}

func TestMCKernels(t *testing.T) {
	eachDSP(t, func(t *testing.T) {
		rng := rand.New(rand.NewPCG(7, 8))
		src := make([]uint8, 40*40)
		for range 3000 {
			for i := range src {
				src[i] = uint8(rng.IntN(256))
				if rng.IntN(4) == 0 {
					src[i] = 255
				}
			}
			w, h := []int{8, 16}[rng.IntN(2)], []int{4, 8, 16}[rng.IntN(3)]
			stride, dstride := w+1+rng.IntN(20), w+rng.IntN(20)
			mode, rnd := rng.IntN(4), rng.IntN(2)
			got, want := make([]uint8, h*dstride), make([]uint8, h*dstride)
			for i := range got {
				got[i] = uint8(rng.IntN(256))
			}
			copy(want, got)
			putHalfKernel(got, dstride, src, stride, w, h, mode, rnd)
			putHalfRef(want, dstride, src, stride, w, h, mode, rnd)
			if !bytes.Equal(got, want) {
				t.Fatalf("putHalf w %d h %d mode %d rnd %d differs", w, h, mode, rnd)
			}
			putHalfGo(got, dstride, src, stride, w, h, mode, rnd)
			if !bytes.Equal(got, want) {
				t.Fatalf("putHalfGo w %d h %d mode %d rnd %d differs", w, h, mode, rnd)
			}
			averageKernel(got, dstride, src, stride, w, h)
			for j := range h {
				for i := range w {
					d := &want[j*dstride+i]
					*d = uint8((int(*d) + int(src[j*stride+i]) + 1) >> 1)
				}
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("average w %d h %d differs", w, h)
			}
			averageGo(got, dstride, src, stride, w, h)
			averageGo(want, dstride, src, stride, w, h)
			if !bytes.Equal(got, want) {
				t.Fatalf("averageGo w %d h %d differs", w, h)
			}
		}
	})
}

func TestQpelKernels(t *testing.T) {
	eachDSP(t, func(t *testing.T) {
		rng := rand.New(rand.NewPCG(9, 10))
		src := make([]uint8, 48*48)
		for range 4000 {
			for i := range src {
				src[i] = uint8(rng.IntN(256))
				if rng.IntN(3) == 0 {
					src[i] = uint8(255 * rng.IntN(2))
				}
			}
			w, h := []int{8, 16}[rng.IntN(2)], []int{4, 8, 9, 16, 17}[rng.IntN(5)]
			stride := w + 7 + rng.IntN(16)
			step := 1
			if rng.IntN(2) == 0 {
				step = stride
			}
			dstride, frac, rnd := w+rng.IntN(16), 1+rng.IntN(3), rng.IntN(2)
			if (h-1)*stride+w+7*step > len(src) {
				continue
			}
			got, want := make([]uint8, h*dstride), make([]uint8, h*dstride)
			for i := range got {
				got[i] = uint8(rng.IntN(256))
			}
			copy(want, got)
			qpelKernel(got, dstride, src, stride, step, w, h, frac, rnd)
			qpelRef(want, dstride, src, stride, step, w, h, frac, rnd)
			if !bytes.Equal(got, want) {
				t.Fatalf("qpel w %d h %d step %d frac %d rnd %d differs", w, h, step, frac, rnd)
			}
			qpelFilterGo(got, dstride, src, stride, step, w, h, frac, rnd)
			if !bytes.Equal(got, want) {
				t.Fatalf("qpelFilterGo w %d h %d step %d frac %d rnd %d differs", w, h, step, frac, rnd)
			}
		}
	})
}

func TestBlockKernels(t *testing.T) {
	blockKernelCases(t)
	eachDSP(t, blockKernelCases)
}

func blockKernelCases(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	for n := range 20000 {
		var b [64]int32
		for i := range b {
			switch n % 3 {
			case 0:
				b[i] = int32(rng.IntN(1024) - 512)
			case 1:
				b[i] = int32(rng.IntN(1<<21) - 1<<20)
			default:
				b[i] = int32(rng.IntN(70000) - 35000)
			}
		}
		stride := 8 + rng.IntN(24)
		got, want := make([]uint8, 7*stride+8), make([]uint8, 7*stride+8)
		for i := range got {
			got[i] = uint8(rng.IntN(256))
		}
		copy(want, got)
		ref := append([]uint8(nil), got...)
		putBlockGo(ref, stride, &b)
		putBlockKernel(got, stride, &b)
		for r := range 8 {
			for c := range 8 {
				want[r*stride+c] = uint8(max(0, min(255, int64(b[r*8+c]))))
			}
		}
		if !bytes.Equal(got, want) || !bytes.Equal(ref, want) {
			t.Fatalf("putBlock differs for %v", b)
		}
		for i := range got {
			got[i] = uint8(rng.IntN(256))
		}
		copy(want, got)
		copy(ref, got)
		addBlockGo(ref, stride, &b)
		addBlockKernel(got, stride, &b)
		for r := range 8 {
			for c := range 8 {
				want[r*stride+c] = uint8(max(0, min(255, int64(want[r*stride+c])+int64(b[r*8+c]))))
			}
		}
		if !bytes.Equal(got, want) || !bytes.Equal(ref, want) {
			t.Fatalf("addBlock differs for %v", b)
		}
	}
}

func qpelRef(dst []uint8, dstride int, src []uint8, stride, step, w, h, frac, rnd int) {
	for j := range h {
		for i := range w {
			at := func(k int) int32 { return int32(src[j*stride+i+k*step]) }
			acc := 160*(at(3)+at(4)) - 48*(at(2)+at(5)) + 24*(at(1)+at(6)) - 8*(at(0)+at(7))
			v := max(0, min(255, (acc+128-int32(rnd))>>8))
			switch frac {
			case 1:
				v = (at(3) + v + 1 - int32(rnd)) >> 1
			case 3:
				v = (v + at(4) + 1 - int32(rnd)) >> 1
			}
			dst[j*dstride+i] = uint8(v)
		}
	}
}

func putHalfRef(dst []uint8, dstride int, src []uint8, stride, w, h, mode, rnd int) {
	for j := range h {
		for i := range w {
			at := func(dx, dy int) int { return int(src[(j+dy)*stride+i+dx]) }
			var v int
			switch mode {
			case 0:
				v = at(0, 0)
			case 1:
				v = (at(0, 0) + at(1, 0) + 1 - rnd) >> 1
			case 2:
				v = (at(0, 0) + at(0, 1) + 1 - rnd) >> 1
			default:
				v = (at(0, 0) + at(1, 0) + at(0, 1) + at(1, 1) + 2 - rnd) >> 2
			}
			dst[j*dstride+i] = uint8(v)
		}
	}
}

func TestIDCTKernels(t *testing.T) {
	eachDSP(t, func(t *testing.T) {
		rng := rand.New(rand.NewPCG(5, 6))
		for _, b := range idctBlocks(rng, 200000) {
			got, want := b, b
			islowKernel(&got)
			islowGo(&want)
			if got != want {
				t.Fatalf("islow differs for %v:\n%v\n%v", b, got, want)
			}
			got, want = b, b
			xvidKernel(&got)
			xvidGo(&want)
			if got != want {
				t.Fatalf("xvid differs for %v:\n%v\n%v", b, got, want)
			}
		}
	})
}
