package pdf

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
)

// buildPDF returns a PDF holding objs as objects 1, 2, and so on, with
// an xref stream whose dictionary includes trailer. inStream maps the
// numbers of further objects to the object stream that holds them.
func buildPDF(objs []string, inStream map[int]int, trailer string) []byte {
	var b bytes.Buffer
	b.WriteString(header)
	size := len(objs) + 1
	for num := range inStream {
		size = max(size, num+1)
	}
	entries := make([][]byte, size)
	for i, body := range objs {
		entry := []byte{1, 0, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(entry[1:5], uint32(b.Len()))
		entries[i+1] = entry
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	for num, strm := range inStream {
		entries[num] = []byte{2, 0, 0, 0, byte(strm), 0}
	}
	var data []byte
	for _, e := range entries {
		if e == nil {
			e = make([]byte, 6)
		}
		data = append(data, e...)
	}
	off := b.Len()
	fmt.Fprintf(&b, "%d 0 obj\n<</Type/XRef/Size %d/W[1 4 1]/Length %d%s>>\nstream\n", size, size, len(data), trailer)
	b.Write(data)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", off)
	return b.Bytes()
}

func mustOpen(t *testing.T, data []byte) *Reader {
	t.Helper()
	r, err := NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	return r
}

func TestXrefPrevLoop(t *testing.T) {
	tests := []struct {
		name string
		pdf  []byte
	}{
		{"xref stream", xrefStreamPDF(fmt.Sprintf("/Type/XRef/Size 1/W[1 1 1]/Prev %d", len(header)), []byte{0, 0, 0})},
		{"xref table", xrefTablePDF("0 1\n0000000000 65535 f \n", fmt.Sprintf("<</Size 1/Prev %d>>", len(header)))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewReader(bytes.NewReader(tt.pdf), int64(len(tt.pdf)))
			if err == nil || !strings.Contains(err.Error(), "xref Prev loop") {
				t.Fatalf("NewReader: %v, want xref Prev loop error", err)
			}
		})
	}
}

func TestResolveCycle(t *testing.T) {
	tests := []struct {
		name    string
		pdf     []byte
		wantErr string
	}{
		{
			// Object 2 is in object stream 2.
			name:    "object in itself",
			pdf:     buildPDF([]string{"<</Type/Catalog/Pages 2 0 R>>"}, map[int]int{2: 2}, "/Root 1 0 R"),
			wantErr: "nested too deeply",
		},
		{
			// Object 3 is in object stream 2, whose /N is object 3.
			name: "object stream N in itself",
			pdf: buildPDF([]string{
				"<</Type/Catalog/Pages 3 0 R>>",
				"<</Type/ObjStm/N 3 0 R/First 4/Length 0>>\nstream\n\nendstream",
			}, map[int]int{3: 2}, "/Root 1 0 R"),
			wantErr: "nested too deeply",
		},
		{
			// Object 3 is in object stream 2, which extends itself.
			name: "object stream Extends itself",
			pdf: buildPDF([]string{
				"<</Type/Catalog/Pages 3 0 R>>",
				"<</Type/ObjStm/N 0/First 4/Extends 2 0 R/Length 0>>\nstream\n\nendstream",
			}, map[int]int{3: 2}, "/Root 1 0 R"),
			wantErr: "Extends chain too long",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := mustOpen(t, tt.pdf)
			v := recovered(func() { r.NumPage() })
			if v == nil || !strings.Contains(fmt.Sprint(v), tt.wantErr) {
				t.Fatalf("NumPage panicked with %v, want %q", v, tt.wantErr)
			}
		})
	}
}

func TestPageTreeCycle(t *testing.T) {
	r := mustOpen(t, buildPDF([]string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Count 2/Kids[2 0 R 3 0 R]>>",
		"<</Type/Page/Parent 3 0 R>>",
	}, nil, "/Root 1 0 R"))
	if p := r.Page(1); !p.V.IsNull() {
		t.Errorf("Page(1) = %v, want null", p.V)
	}
	p := Page{r.Trailer().Key("Root").Key("Pages").Key("Kids").Index(1)}
	if v := p.Resources(); !v.IsNull() {
		t.Errorf("Resources() = %v, want null", v)
	}
}

func TestUnterminatedHexString(t *testing.T) {
	// Interpret used to loop forever at the end of the stream.
	Interpret(streamValue("<41 42 "), func(stk *Stack, op string) {
		t.Errorf("unexpected operator %q", op)
	})
}

// deflatedStreamValue returns a FlateDecode stream Value holding data.
func deflatedStreamValue(data string) Value {
	z := string(deflate([]byte(data)))
	r := &Reader{f: strings.NewReader(z), end: int64(len(z))}
	return Value{r, objptr{}, stream{hdr: dict{"Length": int64(len(z)), "Filter": name("FlateDecode")}}}
}

func TestObjectNesting(t *testing.T) {
	// Each level of nesting is a level of recursion in the parser.
	// Without a limit, deep enough nesting exhausts the stack, which
	// is a fatal error.
	const depth = 10000
	arrays := strings.Repeat("[", depth)
	objStm := "3 0 " + arrays
	tests := []struct {
		name string
		f    func()
	}{
		{"content stream arrays", func() {
			Interpret(deflatedStreamValue(arrays), func(*Stack, string) {})
		}},
		{"content stream dictionaries", func() {
			Interpret(deflatedStreamValue(strings.Repeat("<</A ", depth)), func(*Stack, string) {})
		}},
		{"trailer", func() {
			pdf := xrefTablePDF("0 1\n0000000000 65535 f \n", "<</Size 1/A "+arrays+">>")
			if _, err := NewReader(bytes.NewReader(pdf), int64(len(pdf))); err != nil {
				panic(err)
			}
		}},
		{"indirect object", func() {
			mustOpen(t, buildPDF([]string{"<</Type/Catalog/Pages 2 0 R>>", arrays}, nil, "/Root 1 0 R")).NumPage()
		}},
		{"indirect object definitions", func() {
			mustOpen(t, buildPDF([]string{"<</Type/Catalog/Pages 2 0 R>>", strings.Repeat("2 0 obj ", depth)}, nil, "/Root 1 0 R")).NumPage()
		}},
		{"object stream", func() {
			mustOpen(t, buildPDF([]string{
				"<</Type/Catalog/Pages 3 0 R>>",
				fmt.Sprintf("<</Type/ObjStm/N 1/First 4/Length %d>>\nstream\n%s\nendstream", len(objStm), objStm),
			}, map[int]int{3: 2}, "/Root 1 0 R")).NumPage()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := recovered(tt.f)
			if v == nil || !strings.Contains(fmt.Sprint(v), "objects nested too deeply") {
				t.Fatalf("got %v, want objects nested too deeply", v)
			}
		})
	}
}
