package pdf

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
)

// header starts every test file. The padding makes even a file with an
// empty body longer than the 100 bytes NewReader reads from its end.
const header = "%PDF-1.7\n%" + "................................................................\n"

// xrefStreamPDF returns a PDF whose only object is an xref stream with
// the given dictionary entries and data. A /Length entry is added
// unless dict has one.
func xrefStreamPDF(dict string, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString(header)
	off := b.Len()
	if !strings.Contains(dict, "/Length") {
		dict += fmt.Sprintf("/Length %d", len(data))
	}
	fmt.Fprintf(&b, "1 0 obj\n<<%s>>\nstream\n", dict)
	b.Write(data)
	b.WriteString("\nendstream\nendobj\n")
	fmt.Fprintf(&b, "startxref\n%d\n%%%%EOF\n", off)
	return b.Bytes()
}

// xrefTablePDF returns a PDF with no objects and the given
// cross-reference table and trailer dictionary.
func xrefTablePDF(table, trailer string) []byte {
	var b bytes.Buffer
	b.WriteString(header)
	off := b.Len()
	fmt.Fprintf(&b, "xref\n%strailer\n%s\nstartxref\n%d\n%%%%EOF\n", table, trailer, off)
	return b.Bytes()
}

func deflate(data []byte) []byte {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	w.Write(data)
	w.Close()
	return b.Bytes()
}

// maxTestAlloc is far more than any of the inputs below need, and far
// less than the unbounded allocations they used to cause.
const maxTestAlloc = 64 << 20

// allocated returns the number of bytes f allocates.
// Its result is only meaningful in a test that does not run in parallel.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestNewReaderLimits(t *testing.T) {
	tests := []struct {
		name    string
		pdf     []byte
		wantErr string // empty if NewReader should succeed
	}{
		{
			name:    "xref stream Size too large",
			pdf:     xrefStreamPDF("/Type/XRef/Size 4000000000/W[1 1 1]", nil),
			wantErr: "xref stream Size",
		},
		{
			name:    "xref stream Size negative",
			pdf:     xrefStreamPDF("/Type/XRef/Size -1/W[1 1 1]", nil),
			wantErr: "xref stream Size",
		},
		{
			// The declared Size is valid, but the table only holds
			// the entries the stream really has.
			name:    "xref stream Size at limit",
			pdf:     xrefStreamPDF(fmt.Sprintf("/Type/XRef/Size %d/W[1 1 1]", maxObjectNumber+1), nil),
			wantErr: "error reading xref stream",
		},
		{
			name:    "xref stream Size past limit",
			pdf:     xrefStreamPDF(fmt.Sprintf("/Type/XRef/Size %d/W[1 1 1]", maxObjectNumber+2), nil),
			wantErr: "xref stream Size",
		},
		{
			name:    "W width too large",
			pdf:     xrefStreamPDF("/Type/XRef/Size 1/W[1 1099511627776 1]", nil),
			wantErr: "invalid W array",
		},
		{
			// Entries of no width would let Index alone size the table.
			name:    "W widths zero",
			pdf:     xrefStreamPDF(fmt.Sprintf("/Type/XRef/Size 1/W[0 0 0]/Index[0 %d]", maxObjectNumber), nil),
			wantErr: "invalid W array",
		},
		{
			name:    "W width negative",
			pdf:     xrefStreamPDF("/Type/XRef/Size 1/W[1 -1 1]", nil),
			wantErr: "invalid W array",
		},
		{
			name:    "Index start too large",
			pdf:     xrefStreamPDF("/Type/XRef/Size 1/Index[4000000000 1]/W[1 1 1]", []byte{1, 0, 0}),
			wantErr: "invalid Index pair",
		},
		{
			name:    "Index count too large",
			pdf:     xrefStreamPDF("/Type/XRef/Size 1/Index[0 4000000000]/W[1 1 1]", []byte{1, 0, 0}),
			wantErr: "invalid Index pair",
		},
		{
			name:    "Index count negative",
			pdf:     xrefStreamPDF("/Type/XRef/Size 1/Index[0 -1]/W[1 1 1]", nil),
			wantErr: "invalid Index pair",
		},
		{
			// An entry past the declared Size is added to the table.
			name: "Index entry beyond Size",
			pdf:  xrefStreamPDF("/Type/XRef/Size 1/Index[100000 1]/W[1 1 1]", []byte{1, 0, 0}),
		},
		{
			// The table holds the entries a file has, however
			// high their object numbers.
			name: "xref stream entry with highest object number",
			pdf:  xrefStreamPDF(fmt.Sprintf("/Type/XRef/Size 1/Index[%d 1]/W[1 1 1]", maxObjectNumber), []byte{1, 0, 0}),
		},
		{
			name: "xref table entry with highest object number",
			pdf:  xrefTablePDF(fmt.Sprintf("%d 1\n0000000010 00000 n \n", maxObjectNumber), fmt.Sprintf("<</Size %d>>", maxObjectNumber+1)),
		},
		{
			name: "xref stream with too many entries",
			pdf: xrefStreamPDF(fmt.Sprintf("/Type/XRef/Size %d/W[1 1 1]/Filter/FlateDecode", maxXrefEntries+1),
				deflate(bytes.Repeat([]byte{1, 0, 0}, maxXrefEntries+1))),
			wantErr: "cross-reference entries",
		},
		{
			name:    "stream Length negative",
			pdf:     xrefStreamPDF("/Type/XRef/Size 1/W[1 1 1]/Length -1", []byte{1, 0, 0}),
			wantErr: "negative stream Length",
		},
		{
			name: "stream Length past end of file",
			pdf:  xrefStreamPDF("/Type/XRef/Size 1/W[1 1 1]/Length 1099511627776", []byte{1, 0, 0}),
		},
		{
			name: "predictor Columns too large",
			pdf: xrefStreamPDF("/Type/XRef/Size 1/W[1 1 1]/Filter/FlateDecode/DecodeParms<</Predictor 12/Columns 1099511627776>>",
				deflate([]byte{2, 1, 0, 0})),
			wantErr: "invalid FlateDecode Columns",
		},
		{
			name: "predictor Columns negative",
			pdf: xrefStreamPDF("/Type/XRef/Size 1/W[1 1 1]/Filter/FlateDecode/DecodeParms<</Predictor 12/Columns -2>>",
				deflate([]byte{2, 1, 0, 0})),
			wantErr: "invalid FlateDecode Columns",
		},
		{
			name:    "xref table subsection too large",
			pdf:     xrefTablePDF("4000000000 1\n0000000000 65535 f \n", "<</Size 1>>"),
			wantErr: "invalid subsection",
		},
		{
			name:    "xref table subsection count negative",
			pdf:     xrefTablePDF("0 -1\n", "<</Size 1>>"),
			wantErr: "invalid subsection",
		},
		{
			name:    "xref table Size negative",
			pdf:     xrefTablePDF("0 1\n0000000000 65535 f \n", "<</Size -1>>"),
			wantErr: "negative trailer /Size",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			n := allocated(func() {
				_, err = NewReader(bytes.NewReader(tt.pdf), int64(len(tt.pdf)))
			})
			if n > maxTestAlloc {
				t.Errorf("NewReader allocated %d bytes, want at most %d", n, maxTestAlloc)
			}
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("NewReader: %v", err)
			case tt.wantErr != "" && err == nil:
				t.Fatalf("NewReader succeeded, want error containing %q", tt.wantErr)
			case tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr):
				t.Fatalf("NewReader: %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestCheckObjectRange(t *testing.T) {
	tests := []struct {
		start, n int64
		ok       bool
	}{
		{0, 0, true},
		{0, maxObjectNumber + 1, true},
		{0, maxObjectNumber + 2, false},
		{maxObjectNumber, 1, true},
		{maxObjectNumber, 2, false},
		{maxObjectNumber + 1, 0, false},
		{-1, 1, false},
		{0, -1, false},
		{1, 1<<63 - 1, false},
	}
	for _, tt := range tests {
		if err := checkObjectRange(tt.start, tt.n); (err == nil) != tt.ok {
			t.Errorf("checkObjectRange(%d, %d) = %v, want ok=%v", tt.start, tt.n, err, tt.ok)
		}
	}
}

// streamValue returns a stream Value holding data, with no filter.
func streamValue(data string) Value {
	r := &Reader{f: strings.NewReader(data), end: int64(len(data))}
	return Value{r, objptr{}, stream{hdr: dict{"Length": int64(len(data))}}}
}

// flateStreamValue returns a FlateDecode stream Value that decodes to
// n zero bytes.
func flateStreamValue(n int) Value {
	var b bytes.Buffer
	w, _ := zlib.NewWriterLevel(&b, zlib.BestSpeed)
	zero := make([]byte, 1<<20)
	for n > 0 {
		m := min(n, len(zero))
		w.Write(zero[:m])
		n -= m
	}
	w.Close()
	data := b.String()
	r := &Reader{f: strings.NewReader(data), end: int64(len(data))}
	return Value{r, objptr{}, stream{hdr: dict{"Length": int64(len(data)), "Filter": name("FlateDecode")}}}
}

func TestStreamLimit(t *testing.T) {
	tests := []struct {
		name    string
		n       int
		wantErr string // empty if the read should succeed
	}{
		{"at limit", maxStreamLength, ""},
		{"past limit", maxStreamLength + 1, "stream longer than"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := flateStreamValue(tt.n)
			var n int64
			var err error
			alloc := allocated(func() { n, err = io.Copy(io.Discard, v.Reader()) })
			if alloc > maxTestAlloc {
				t.Errorf("reading stream allocated %d bytes, want at most %d", alloc, maxTestAlloc)
			}
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("reading stream: %v", err)
			case tt.wantErr == "" && n != int64(tt.n):
				t.Fatalf("read %d bytes, want %d", n, tt.n)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("reading stream: %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

// recovered calls f and returns the value it panics with, if any.
func recovered(f func()) (v any) {
	defer func() { v = recover() }()
	f()
	return nil
}

func TestInterpretLimits(t *testing.T) {
	ignore := func(stk *Stack, op string) {}
	tests := []struct {
		name    string
		content string
		do      func(stk *Stack, op string)
		wantErr string // empty if Interpret should succeed
	}{
		{
			name:    "operands at limit",
			content: strings.Repeat("1 ", maxObjectValues) + "op",
			do:      ignore,
		},
		{
			name:    "operands consumed by operators",
			content: strings.Repeat("1 1 op ", maxObjectValues),
			do:      func(stk *Stack, op string) { stk.Pop(); stk.Pop() },
		},
		{
			name:    "too many operands",
			content: strings.Repeat("1 ", maxObjectValues+1),
			do:      ignore,
			wantErr: "more than",
		},
		{
			name:    "array too long",
			content: "[" + strings.Repeat("1 ", maxObjectValues) + "]",
			do:      ignore,
			wantErr: "more than",
		},
		{
			name:    "nested arrays too long",
			content: strings.Repeat("[1 1 1 1 1 1 1] ", maxObjectValues/8+1),
			do:      ignore,
			wantErr: "more than",
		},
		{
			name:    "too many dictionary values pushed",
			content: "1 dict begin /x 1 def " + strings.Repeat("x ", maxObjectValues+1),
			do:      ignore,
			wantErr: "more than",
		},
		{
			name:    "too many values pushed by operators",
			content: strings.Repeat("op ", maxObjectValues+1),
			do:      func(stk *Stack, op string) { stk.Push(Value{}) },
			wantErr: "more than",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			strm := streamValue(tt.content)
			var v any
			n := allocated(func() { v = recovered(func() { Interpret(strm, tt.do) }) })
			if n > maxTestAlloc {
				t.Errorf("Interpret allocated %d bytes, want at most %d", n, maxTestAlloc)
			}
			switch {
			case tt.wantErr == "" && v != nil:
				t.Fatalf("Interpret panicked: %v", v)
			case tt.wantErr != "" && (v == nil || !strings.Contains(fmt.Sprint(v), tt.wantErr)):
				t.Fatalf("Interpret panicked with %v, want %q", v, tt.wantErr)
			}
		})
	}
}

func TestReadCmapLimits(t *testing.T) {
	tests := []struct {
		name string
		cmap string
	}{
		{"codespacerange count too large", "99999999 begincodespacerange <00> <FF> endcodespacerange"},
		{"bfchar count too large", "99999999 beginbfchar <01> <0041> endbfchar"},
		{"bfrange count too large", "99999999 beginbfrange <01> <02> <0041> endbfrange"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var m *cmap
			n := allocated(func() { m = readCmap(streamValue(tt.cmap)) })
			if n > maxTestAlloc {
				t.Errorf("readCmap allocated %d bytes, want at most %d", n, maxTestAlloc)
			}
			if m != nil {
				t.Errorf("readCmap = %+v, want nil", m)
			}
		})
	}
}

// TestXrefSparse checks that a cross-reference entry with a high object
// number costs no more memory than one with a low object number.
func TestXrefSparse(t *testing.T) {
	const maxAlloc = 1 << 20
	tests := []struct {
		name string
		pdf  []byte
		want int // entries in the table
	}{
		{
			name: "xref stream",
			pdf:  xrefStreamPDF(fmt.Sprintf("/Type/XRef/Size 1/Index[%d 1]/W[1 1 1]", maxObjectNumber), []byte{1, 10, 0}),
			want: 1,
		},
		{
			name: "xref table",
			pdf:  xrefTablePDF(fmt.Sprintf("%d 1\n0000000010 00000 n \n", maxObjectNumber), fmt.Sprintf("<</Size %d>>", maxObjectNumber+1)),
			want: 1,
		},
		{
			// Entries at or past the trailer's /Size are dropped.
			name: "xref table entry past Size",
			pdf:  xrefTablePDF(fmt.Sprintf("%d 1\n0000000010 00000 n \n", maxObjectNumber), "<</Size 1>>"),
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r *Reader
			var err error
			n := allocated(func() {
				r, err = NewReader(bytes.NewReader(tt.pdf), int64(len(tt.pdf)))
			})
			if err != nil {
				t.Fatalf("NewReader: %v", err)
			}
			if n > maxAlloc {
				t.Errorf("NewReader allocated %d bytes, want at most %d", n, maxAlloc)
			}
			if len(r.xref) != tt.want {
				t.Errorf("xref table has %d entries, want %d", len(r.xref), tt.want)
			}
		})
	}
}

func TestGetPlainTextLimit(t *testing.T) {
	tests := []struct {
		name    string
		limit   int
		want    string
		wantErr bool
	}{
		{name: "under limit", limit: 100, want: "hello\nworld"},
		{name: "at limit", limit: 11, want: "hello\nworld"},
		{name: "over limit", limit: 10, wantErr: true},
		{name: "zero limit", limit: 0, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			contents := streamValue("BT (hello) Tj T* (world) Tj ET")
			page := Page{V: Value{contents.r, objptr{}, dict{"Contents": contents.data}}}
			got, err := page.GetPlainTextLimit(map[string]*Font{}, tt.limit)
			if tt.wantErr {
				if !errors.Is(err, ErrTextLimit) {
					t.Fatalf("GetPlainTextLimit = %q, %v, want ErrTextLimit", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("GetPlainTextLimit = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestStreamFilterChainLimit(t *testing.T) {
	filters := make(array, 9)
	for i := range filters {
		filters[i] = name("ASCII85Decode")
	}
	v := streamValue("hello")
	s := v.data.(stream)
	s.hdr["Filter"] = filters
	v.data = s

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = v.Reader()
	}()
	if recovered == nil || !strings.Contains(fmt.Sprint(recovered), "stream filters") {
		t.Fatalf("Reader() with 9 filters recovered = %v, want stream filters error", recovered)
	}
}

func TestCMapReplacementLimit(t *testing.T) {
	bigRepl := strings.Repeat("0041", 32) // 64+ bytes after hex decode (128 hex chars = 64 bytes -> make 66 bytes)
	bigRepl += "0041"
	cmapSrc := "1 begincodespacerange\n<00> <ff>\nendcodespacerange\n" +
		"1 beginbfchar\n<41> <" + bigRepl + ">\nendbfchar\n"
	v := streamValue(cmapSrc)

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = readCmap(v)
	}()
	if recovered == nil || !strings.Contains(fmt.Sprint(recovered), "CMap replacement") {
		t.Fatalf("readCmap with oversized replacement recovered = %v, want CMap replacement error", recovered)
	}
}

func TestInterpretDictAndDefLimits(t *testing.T) {
	t.Run("nested dicts", func(t *testing.T) {
		var sb strings.Builder
		for i := 0; i < 65; i++ {
			sb.WriteString("0 dict begin ")
		}
		v := streamValue(sb.String())
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			Interpret(v, func(*Stack, string) {})
		}()
		if recovered == nil || !strings.Contains(fmt.Sprint(recovered), "nested dictionaries") {
			t.Fatalf("Interpret with 65 dicts recovered = %v, want nested dictionaries error", recovered)
		}
	})

	t.Run("too many defs", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString("0 dict begin ")
		for i := 0; i < 4097; i++ {
			sb.WriteString("/k 1 def ")
		}
		v := streamValue(sb.String())
		var recovered any
		func() {
			defer func() { recovered = recover() }()
			Interpret(v, func(*Stack, string) {})
		}()
		if recovered == nil || !strings.Contains(fmt.Sprint(recovered), "dictionary definitions") {
			t.Fatalf("Interpret with 4097 defs recovered = %v, want dictionary definitions error", recovered)
		}
	})
}
