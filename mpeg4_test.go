package mpeg4

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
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
		"sp_resync":     func(v *vol, q quirks) bool { return !v.partitioned && !v.resyncDisable },
		"asp_b":         func(v *vol, q quirks) bool { return !v.lowDelay },
		"asp_qpel":      func(v *vol, q quirks) bool { return v.quarterSample },
		"asp_mpegquant": func(v *vol, q quirks) bool { return v.quantType },
		"asp_ilace":     func(v *vol, q quirks) bool { return v.interlaced && v.width == 352 },
		"xvid_gmc":      func(v *vol, q quirks) bool { return v.sprite == spriteGMC && q.xvidBuild > 0 && q.xvidIDCT() },
		"xvid_qpel":     func(v *vol, q quirks) bool { return v.quarterSample && q.xvidBuild > 0 },
		"xvid_packed":   func(v *vol, q quirks) bool { return q.xvidBuild > 0 },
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
	data, err := os.ReadFile("testdata/sh_qcif.h263")
	if err != nil {
		t.Fatal(err)
	}
	if !isShortHeader(data) {
		t.Error("sh_qcif.h263: no short-header start")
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
