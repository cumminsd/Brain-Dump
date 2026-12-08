package semantic_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/darin/braindump/internal/semantic"
)

func TestChunkMarkdown_SkipsFrontmatterCodeFencesAndEventFooter(t *testing.T) {
	t.Parallel()
	md := `---
title: Architecture
aliases: [Arch]
---

# Architecture

Intro paragraph about caching.

` + "```go\nfunc secretCode() {}\n```" + `

## Search Design

Hybrid search fuses FTS5 and vectors.

<!-- braindump:events:start -->
## Events

- [[events/2026-12-03T10-00|2026-12-03 10:00 — Repeated Event Noise]]
<!-- braindump:events:end -->
`
	chunks := semantic.ChunkMarkdown("docs/Arch.md", md, 512)
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d: %+v", len(chunks), chunks)
	}
	if chunks[0].Heading != "Architecture" || !bytes.Contains([]byte(chunks[0].Text), []byte("Intro paragraph")) {
		t.Fatalf("unexpected chunk[0]: %+v", chunks[0])
	}
	if chunks[1].Heading != "Search Design" || !bytes.Contains([]byte(chunks[1].Text), []byte("Hybrid search")) {
		t.Fatalf("unexpected chunk[1]: %+v", chunks[1])
	}
	for _, c := range chunks {
		if bytes.Contains([]byte(c.Text), []byte("secretCode")) {
			t.Fatalf("code fence leaked into chunk: %+v", c)
		}
		if bytes.Contains([]byte(c.Text), []byte("Repeated Event Noise")) {
			t.Fatalf("event footer leaked into chunk: %+v", c)
		}
	}
}

func TestWordPieceTokenizer_BasicAndSubwords(t *testing.T) {
	t.Parallel()
	vocab := "[PAD]\n[UNK]\n[CLS]\n[SEP]\nhello\nworld\nplay\n##ing\n"
	tok, err := semantic.NewWordPieceTokenizerFromBytes([]byte(vocab))
	if err != nil {
		t.Fatalf("NewWordPieceTokenizerFromBytes: %v", err)
	}
	ids := tok.Encode("Hello playing unknownword!", 16)
	// Expected: [CLS]=2, hello=4, play=6, ##ing=7, [UNK]=1, [UNK]=1 ('!'), [SEP]=3
	want := []int{2, 4, 6, 7, 1, 1, 3}
	if len(ids) != len(want) {
		t.Fatalf("got ids %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids[%d] = %d, want %d (full=%v)", i, ids[i], want[i], ids)
		}
	}
}

func TestCosineSimilarity_VectorRoundTrip_And_RRF(t *testing.T) {
	t.Parallel()
	a := []float32{1, 0, 0}
	b := []float32{0.6, 0.8, 0}
	sim := semantic.CosineSimilarity(a, b)
	if math.Abs(float64(sim)-0.6) > 1e-5 {
		t.Fatalf("expected cosine similarity 0.6, got %v", sim)
	}

	blob := semantic.EncodeVector(b)
	decoded, err := semantic.DecodeVector(blob)
	if err != nil {
		t.Fatalf("DecodeVector: %v", err)
	}
	if len(decoded) != 3 || math.Abs(float64(decoded[1]-0.8)) > 1e-6 {
		t.Fatalf("unexpected decoded vector: %v", decoded)
	}

	fused := semantic.ReciprocalRankFusion(
		[]semantic.LexicalHit{{Path: "a.md", Title: "A", Snippet: "lex A"}, {Path: "b.md", Title: "B", Snippet: "lex B"}},
		[]semantic.SemanticHit{{Path: "c.md", Snippet: "sem C", Score: 0.9}, {Path: "b.md", Snippet: "sem B", Score: 0.8}},
		5,
	)
	if len(fused) != 3 || fused[0].Path != "b.md" || fused[0].MatchType != "hybrid" {
		t.Fatalf("expected b.md ranked #1 as hybrid, got %+v", fused)
	}

	// Exact lexical match must outrank semantic-only matches regardless of path sort order.
	ranked := semantic.ReciprocalRankFusion(
		[]semantic.LexicalHit{{Path: "zzz-exact.md", Title: "Exact", Snippet: "peer reviews"}},
		[]semantic.SemanticHit{{Path: "aaa-weak.md", Snippet: "general notes", Score: 0.30}},
		5,
	)
	if len(ranked) != 2 || ranked[0].Path != "zzz-exact.md" {
		t.Fatalf("expected zzz-exact.md lexical hit to outrank semantic-only aaa-weak.md, got %+v", ranked)
	}
}

func TestLoadSafetensorsBertModel_PureGoEmbed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	vocab := "[PAD]\n[UNK]\n[CLS]\n[SEP]\nbrain\ndump\n"
	if err := os.WriteFile(filepath.Join(dir, "vocab.txt"), []byte(vocab), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{
		"hidden_size":             4,
		"num_hidden_layers":       1,
		"num_attention_heads":     2,
		"intermediate_size":       8,
		"max_position_embeddings": 16,
		"vocab_size":              6,
		"type_vocab_size":         2,
		"layer_norm_eps":          1e-12,
	}
	cfgBytes, _ := json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), cfgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	writeSyntheticBertSafetensors(t, filepath.Join(dir, "model.safetensors"), 6, 16, 2, 4, 8)

	provider, err := semantic.LoadSafetensorsModel(dir, "minilm-test")
	if err != nil {
		t.Fatalf("LoadSafetensorsModel: %v", err)
	}
	if provider.ModelID() != "minilm-test" || provider.Dimensions() != 4 {
		t.Fatalf("unexpected model metadata: id=%s dim=%d", provider.ModelID(), provider.Dimensions())
	}

	v1, err := provider.Embed(context.Background(), "brain dump")
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if len(v1) != 4 {
		t.Fatalf("expected 4 dims, got %d", len(v1))
	}
	var norm float64
	for _, x := range v1 {
		norm += float64(x * x)
	}
	if math.Abs(math.Sqrt(norm)-1.0) > 1e-4 {
		t.Fatalf("expected L2-normalized embedding, norm=%v", math.Sqrt(norm))
	}
}

func writeSyntheticBertSafetensors(t *testing.T, outPath string, vocabSize, maxPos, typeVocab, hidden, inter int) {
	t.Helper()
	type tensorSpec struct {
		name  string
		shape []int
		fill  float32
	}
	specs := []tensorSpec{
		{"embeddings.word_embeddings.weight", []int{vocabSize, hidden}, 0.1},
		{"embeddings.position_embeddings.weight", []int{maxPos, hidden}, 0.05},
		{"embeddings.token_type_embeddings.weight", []int{typeVocab, hidden}, 0.0},
		{"embeddings.LayerNorm.weight", []int{hidden}, 1.0},
		{"embeddings.LayerNorm.bias", []int{hidden}, 0.0},
		{"encoder.layer.0.attention.self.query.weight", []int{hidden, hidden}, 0.2},
		{"encoder.layer.0.attention.self.query.bias", []int{hidden}, 0.0},
		{"encoder.layer.0.attention.self.key.weight", []int{hidden, hidden}, 0.2},
		{"encoder.layer.0.attention.self.key.bias", []int{hidden}, 0.0},
		{"encoder.layer.0.attention.self.value.weight", []int{hidden, hidden}, 0.2},
		{"encoder.layer.0.attention.self.value.bias", []int{hidden}, 0.0},
		{"encoder.layer.0.attention.output.dense.weight", []int{hidden, hidden}, 0.2},
		{"encoder.layer.0.attention.output.dense.bias", []int{hidden}, 0.0},
		{"encoder.layer.0.attention.output.LayerNorm.weight", []int{hidden}, 1.0},
		{"encoder.layer.0.attention.output.LayerNorm.bias", []int{hidden}, 0.0},
		{"encoder.layer.0.intermediate.dense.weight", []int{inter, hidden}, 0.1},
		{"encoder.layer.0.intermediate.dense.bias", []int{inter}, 0.0},
		{"encoder.layer.0.output.dense.weight", []int{hidden, inter}, 0.1},
		{"encoder.layer.0.output.dense.bias", []int{hidden}, 0.0},
		{"encoder.layer.0.output.LayerNorm.weight", []int{hidden}, 1.0},
		{"encoder.layer.0.output.LayerNorm.bias", []int{hidden}, 0.0},
	}

	header := make(map[string]any, len(specs))
	var rawBuf bytes.Buffer
	for _, sp := range specs {
		n := 1
		for _, d := range sp.shape {
			n *= d
		}
		start := rawBuf.Len()
		for i := 0; i < n; i++ {
			val := sp.fill
			if sp.name == "embeddings.word_embeddings.weight" {
				val = sp.fill * float32(i%vocabSize+1)
			}
			_ = binary.Write(&rawBuf, binary.LittleEndian, val)
		}
		end := rawBuf.Len()
		header[sp.name] = map[string]any{
			"dtype":        "F32",
			"shape":        sp.shape,
			"data_offsets": []int{start, end},
		}
	}
	// Real HuggingFace BERT safetensors files include embeddings.position_ids as an I64 buffer.
	posStart := rawBuf.Len()
	for i := 0; i < maxPos; i++ {
		_ = binary.Write(&rawBuf, binary.LittleEndian, int64(i))
	}
	header["embeddings.position_ids"] = map[string]any{
		"dtype":        "I64",
		"shape":        []int{1, maxPos},
		"data_offsets": []int{posStart, rawBuf.Len()},
	}
	headerBytes, _ := json.Marshal(header)
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint64(len(headerBytes)))
	out.Write(headerBytes)
	out.Write(rawBuf.Bytes())
	if err := os.WriteFile(outPath, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestModelCatalogAndInstall(t *testing.T) {
	t.Parallel()
	catalog := semantic.BuiltInModelCatalog()
	if len(catalog) < 2 {
		t.Fatalf("expected at least 2 built-in models, got %d", len(catalog))
	}
	if catalog[0].ID != "bge-small-en-v1.5" {
		t.Fatalf("expected bge-small-en-v1.5 first in catalog, got %q", catalog[0].ID)
	}

	tmpModelDir := t.TempDir()
	vocab := "[PAD]\n[UNK]\n[CLS]\n[SEP]\nbrain\ndump\n"
	cfgBytes, _ := json.Marshal(map[string]any{
		"hidden_size":             4,
		"num_hidden_layers":       1,
		"num_attention_heads":     2,
		"intermediate_size":       8,
		"max_position_embeddings": 16,
		"vocab_size":              6,
		"type_vocab_size":         2,
		"layer_norm_eps":          1e-12,
	})
	stPath := filepath.Join(tmpModelDir, "model.safetensors")
	writeSyntheticBertSafetensors(t, stPath, 6, 16, 2, 4, 8)
	stBytes, err := os.ReadFile(stPath)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config.json":
			_, _ = w.Write(cfgBytes)
		case "/vocab.txt":
			_, _ = w.Write([]byte(vocab))
		case "/model.safetensors":
			_, _ = w.Write(stBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	modelsRoot := t.TempDir()
	spec := semantic.ModelSpec{
		ID:      "test-minilm",
		Name:    "Test MiniLM",
		BaseURL: srv.URL,
	}
	installedDir, err := semantic.DownloadModelFiles(context.Background(), srv.Client(), modelsRoot, spec)
	if err != nil {
		t.Fatalf("DownloadModelFiles: %v", err)
	}
	loaded, err := semantic.LoadSafetensorsModel(installedDir, spec.ID)
	if err != nil {
		t.Fatalf("LoadSafetensorsModel after download: %v", err)
	}
	if loaded.ModelID() != "test-minilm" {
		t.Fatalf("expected modelId test-minilm, got %s", loaded.ModelID())
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestDownloadModelFiles_VerifiesSHA256(t *testing.T) {
	t.Parallel()
	files := map[string][]byte{
		"config.json":       []byte(`{"hidden_size":4}`),
		"vocab.txt":         []byte("[PAD]\n[UNK]\n"),
		"model.safetensors": []byte("safetensors-payload"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		data, ok := files[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	// Valid SHA-256 hashes (including uppercase to ensure case-insensitive hex comparison).
	modelsRoot := t.TempDir()
	specOK := semantic.ModelSpec{
		ID:      "verified-model",
		Name:    "Verified",
		BaseURL: srv.URL,
		FileSHA256: map[string]string{
			"config.json":       strings.ToUpper(sha256Hex(files["config.json"])),
			"vocab.txt":         sha256Hex(files["vocab.txt"]),
			"model.safetensors": sha256Hex(files["model.safetensors"]),
		},
	}
	destDir, err := semantic.DownloadModelFiles(context.Background(), srv.Client(), modelsRoot, specOK)
	if err != nil {
		t.Fatalf("expected verified download to succeed, got: %v", err)
	}
	if !semantic.IsModelInstalled(modelsRoot, "verified-model") {
		t.Fatalf("expected verified-model to be installed at %s", destDir)
	}

	// Mismatched SHA-256 must fail fast and clean up temp file without creating target file.
	badRoot := t.TempDir()
	specBad := semantic.ModelSpec{
		ID:      "tampered-model",
		Name:    "Tampered",
		BaseURL: srv.URL,
		FileSHA256: map[string]string{
			"config.json": sha256Hex(files["config.json"]),
			"vocab.txt":   strings.Repeat("0", 64),
		},
	}
	_, err = semantic.DownloadModelFiles(context.Background(), srv.Client(), badRoot, specBad)
	if err == nil {
		t.Fatal("expected checksum mismatch error, got nil")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "sha256") && !strings.Contains(strings.ToLower(err.Error()), "checksum") {
		t.Fatalf("expected sha256/checksum error, got: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(badRoot, "tampered-model", "vocab.txt")); !os.IsNotExist(statErr) {
		t.Fatalf("tampered vocab.txt should not exist, statErr=%v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(badRoot, "tampered-model", "vocab.txt.tmp")); !os.IsNotExist(statErr) {
		t.Fatalf("vocab.txt.tmp should have been cleaned up, statErr=%v", statErr)
	}
}

func TestIsModelInstalled_RejectsTraversalAndSeparators(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	modelsRoot := filepath.Join(parent, "models")
	evilDir := filepath.Join(parent, "evil")
	if err := os.MkdirAll(modelsRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(evilDir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.json", "vocab.txt", "model.safetensors"} {
		if err := os.WriteFile(filepath.Join(evilDir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, badID := range []string{"", " ", ".", "..", "../evil", "a/b", `a\b`} {
		if semantic.IsModelInstalled(modelsRoot, badID) {
			t.Fatalf("IsModelInstalled(%q) must return false", badID)
		}
	}
}

func TestCosineSimilarityBlob_ZeroAllocAndAccuracy(t *testing.T) {
	query := []float32{0.6, 0.8, 0.0, 0.0}
	target := []float32{0.8, 0.6, 0.0, 0.0}
	blob := semantic.EncodeVector(target)

	want := semantic.CosineSimilarity(query, target)
	got, err := semantic.CosineSimilarityBlob(query, blob)
	if err != nil {
		t.Fatalf("CosineSimilarityBlob: %v", err)
	}
	if got != want {
		t.Fatalf("CosineSimilarityBlob = %v, want %v", got, want)
	}

	if _, err := semantic.CosineSimilarityBlob(query, []byte{1, 2, 3}); err == nil {
		t.Fatal("expected error on invalid blob length")
	}

	allocs := testing.AllocsPerRun(100, func() {
		_, _ = semantic.CosineSimilarityBlob(query, blob)
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocations per CosineSimilarityBlob call, got %v", allocs)
	}
}
