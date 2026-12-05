package semantic

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

type bertConfig struct {
	HiddenSize            int     `json:"hidden_size"`
	NumHiddenLayers       int     `json:"num_hidden_layers"`
	NumAttentionHeads     int     `json:"num_attention_heads"`
	IntermediateSize      int     `json:"intermediate_size"`
	MaxPositionEmbeddings int     `json:"max_position_embeddings"`
	LayerNormEps          float64 `json:"layer_norm_eps"`
}

type bertLayer struct {
	qW, qB       []float32
	kW, kB       []float32
	vW, vB       []float32
	attnOutW     []float32
	attnOutB     []float32
	attnLNWeight []float32
	attnLNBias   []float32
	interW       []float32
	interB       []float32
	outW         []float32
	outB         []float32
	outLNWeight  []float32
	outLNBias    []float32
}

// BertEmbeddingModel runs pure-Go in-process BERT/MiniLM sentence embeddings from safetensors weights.
type BertEmbeddingModel struct {
	modelID   string
	cfg       bertConfig
	tokenizer *WordPieceTokenizer
	wordEmb   []float32
	posEmb    []float32
	typeEmb   []float32
	embLN     []float32
	embLNB    []float32
	layers    []bertLayer
}

// LoadSafetensorsModel loads a data-only HuggingFace BERT/MiniLM directory (config.json, vocab.txt, model.safetensors).
func LoadSafetensorsModel(modelDir, modelID string) (*BertEmbeddingModel, error) {
	cfgRaw, err := os.ReadFile(filepath.Join(modelDir, "config.json"))
	if err != nil {
		return nil, fmt.Errorf("read config.json: %w", err)
	}
	var cfg bertConfig
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		return nil, fmt.Errorf("parse config.json: %w", err)
	}
	if cfg.HiddenSize <= 0 || cfg.NumHiddenLayers <= 0 || cfg.NumAttentionHeads <= 0 || cfg.HiddenSize%cfg.NumAttentionHeads != 0 {
		return nil, errors.New("semantic: invalid bert config dimensions")
	}
	if cfg.LayerNormEps <= 0 {
		cfg.LayerNormEps = 1e-12
	}
	if cfg.MaxPositionEmbeddings <= 0 {
		cfg.MaxPositionEmbeddings = 512
	}

	vocabRaw, err := os.ReadFile(filepath.Join(modelDir, "vocab.txt"))
	if err != nil {
		return nil, fmt.Errorf("read vocab.txt: %w", err)
	}
	tok, err := NewWordPieceTokenizerFromBytes(vocabRaw)
	if err != nil {
		return nil, err
	}

	tensors, err := loadSafetensorsFile(filepath.Join(modelDir, "model.safetensors"))
	if err != nil {
		return nil, err
	}

	get := func(name string) ([]float32, error) {
		if v, ok := tensors[name]; ok {
			return v, nil
		}
		if v, ok := tensors["bert."+name]; ok {
			return v, nil
		}
		return nil, fmt.Errorf("semantic: missing tensor %q", name)
	}

	m := &BertEmbeddingModel{
		modelID:   strings.TrimSpace(modelID),
		cfg:       cfg,
		tokenizer: tok,
		layers:    make([]bertLayer, cfg.NumHiddenLayers),
	}
	if m.modelID == "" {
		m.modelID = filepath.Base(modelDir)
	}
	if m.wordEmb, err = get("embeddings.word_embeddings.weight"); err != nil {
		return nil, err
	}
	if m.posEmb, err = get("embeddings.position_embeddings.weight"); err != nil {
		return nil, err
	}
	if m.typeEmb, err = get("embeddings.token_type_embeddings.weight"); err != nil {
		return nil, err
	}
	if m.embLN, err = get("embeddings.LayerNorm.weight"); err != nil {
		return nil, err
	}
	if m.embLNB, err = get("embeddings.LayerNorm.bias"); err != nil {
		return nil, err
	}

	for i := 0; i < cfg.NumHiddenLayers; i++ {
		p := fmt.Sprintf("encoder.layer.%d.", i)
		l := &m.layers[i]
		for _, pair := range []struct {
			dst *[]float32
			key string
		}{
			{&l.qW, p + "attention.self.query.weight"},
			{&l.qB, p + "attention.self.query.bias"},
			{&l.kW, p + "attention.self.key.weight"},
			{&l.kB, p + "attention.self.key.bias"},
			{&l.vW, p + "attention.self.value.weight"},
			{&l.vB, p + "attention.self.value.bias"},
			{&l.attnOutW, p + "attention.output.dense.weight"},
			{&l.attnOutB, p + "attention.output.dense.bias"},
			{&l.attnLNWeight, p + "attention.output.LayerNorm.weight"},
			{&l.attnLNBias, p + "attention.output.LayerNorm.bias"},
			{&l.interW, p + "intermediate.dense.weight"},
			{&l.interB, p + "intermediate.dense.bias"},
			{&l.outW, p + "output.dense.weight"},
			{&l.outB, p + "output.dense.bias"},
			{&l.outLNWeight, p + "output.LayerNorm.weight"},
			{&l.outLNBias, p + "output.LayerNorm.bias"},
		} {
			*pair.dst, err = get(pair.key)
			if err != nil {
				return nil, err
			}
		}
	}
	return m, nil
}

func (m *BertEmbeddingModel) ModelID() string { return m.modelID }
func (m *BertEmbeddingModel) Dimensions() int { return m.cfg.HiddenSize }

// Embed tokenizes text and computes an L2-normalized mean-pooled embedding in pure Go.
func (m *BertEmbeddingModel) Embed(ctx context.Context, text string) ([]float32, error) {
	return m.embedInternal(ctx, text, true)
}

// EmbedSequential computes an embedding without spawning per-layer goroutines,
// ideal when callers already parallelize across files/chunks.
func (m *BertEmbeddingModel) EmbedSequential(ctx context.Context, text string) ([]float32, error) {
	return m.embedInternal(ctx, text, false)
}

func (m *BertEmbeddingModel) embedInternal(ctx context.Context, text string, parallelLinear bool) ([]float32, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	maxSeq := m.cfg.MaxPositionEmbeddings
	if maxSeq > 256 {
		maxSeq = 256
	}
	ids := m.tokenizer.Encode(text, maxSeq)
	seqLen := len(ids)
	h := m.cfg.HiddenSize
	interDim := m.cfg.IntermediateSize

	x := make([]float32, seqLen*h)
	for pos, id := range ids {
		wOff := id * h
		pOff := pos * h
		row := x[pos*h : (pos+1)*h]
		for d := 0; d < h; d++ {
			row[d] = m.wordEmb[wOff+d] + m.posEmb[pOff+d] + m.typeEmb[d]
		}
		layerNormInPlace(row, m.embLN, m.embLNB, m.cfg.LayerNormEps)
	}

	numHeads := m.cfg.NumAttentionHeads
	headDim := h / numHeads
	scale := float32(1.0 / math.Sqrt(float64(headDim)))

	// Reuse scratch buffers across all transformer layers to minimize GC pressure.
	q := make([]float32, seqLen*h)
	k := make([]float32, seqLen*h)
	v := make([]float32, seqLen*h)
	attn := make([]float32, seqLen*h)
	scores := make([]float32, seqLen)
	proj := make([]float32, seqLen*h)
	inter := make([]float32, seqLen*interDim)
	ffnOut := make([]float32, seqLen*h)

	for layerIdx := range m.layers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		l := &m.layers[layerIdx]
		linearBatchInto(x, seqLen, h, h, l.qW, l.qB, q, parallelLinear)
		linearBatchInto(x, seqLen, h, h, l.kW, l.kB, k, parallelLinear)
		linearBatchInto(x, seqLen, h, h, l.vW, l.vB, v, parallelLinear)

		clear(attn)
		for head := 0; head < numHeads; head++ {
			hdOff := head * headDim
			for i := 0; i < seqLen; i++ {
				qi := q[i*h+hdOff : i*h+hdOff+headDim]
				maxScore := float32(-math.MaxFloat32)
				for j := 0; j < seqLen; j++ {
					kj := k[j*h+hdOff : j*h+hdOff+headDim]
					var dot float32
					for d := 0; d < headDim; d++ {
						dot += qi[d] * kj[d]
					}
					s := dot * scale
					scores[j] = s
					if s > maxScore {
						maxScore = s
					}
				}
				var sumExp float64
				for j := 0; j < seqLen; j++ {
					e := math.Exp(float64(scores[j] - maxScore))
					scores[j] = float32(e)
					sumExp += e
				}
				inv := float32(1.0 / sumExp)
				outRow := attn[i*h+hdOff : i*h+hdOff+headDim]
				for j := 0; j < seqLen; j++ {
					w := scores[j] * inv
					vj := v[j*h+hdOff : j*h+hdOff+headDim]
					for d := 0; d < headDim; d++ {
						outRow[d] += w * vj[d]
					}
				}
			}
		}

		linearBatchInto(attn, seqLen, h, h, l.attnOutW, l.attnOutB, proj, parallelLinear)
		for i := range x {
			x[i] += proj[i]
		}
		for pos := 0; pos < seqLen; pos++ {
			layerNormInPlace(x[pos*h:(pos+1)*h], l.attnLNWeight, l.attnLNBias, m.cfg.LayerNormEps)
		}

		linearBatchInto(x, seqLen, h, interDim, l.interW, l.interB, inter, parallelLinear)
		for i, val := range inter {
			inter[i] = gelu(val)
		}
		linearBatchInto(inter, seqLen, interDim, h, l.outW, l.outB, ffnOut, parallelLinear)
		for i := range x {
			x[i] += ffnOut[i]
		}
		for pos := 0; pos < seqLen; pos++ {
			layerNormInPlace(x[pos*h:(pos+1)*h], l.outLNWeight, l.outLNBias, m.cfg.LayerNormEps)
		}
	}

	pooled := make([]float32, h)
	for pos := 0; pos < seqLen; pos++ {
		row := x[pos*h : (pos+1)*h]
		for d := 0; d < h; d++ {
			pooled[d] += row[d]
		}
	}
	var normSq float64
	invSeq := float32(1.0 / float64(seqLen))
	for d := 0; d < h; d++ {
		pooled[d] *= invSeq
		normSq += float64(pooled[d]) * float64(pooled[d])
	}
	if normSq > 0 {
		invNorm := float32(1.0 / math.Sqrt(normSq))
		for d := 0; d < h; d++ {
			pooled[d] *= invNorm
		}
	}
	return pooled, nil
}

func linearBatchInto(x []float32, seqLen, inDim, outDim int, weight, bias, out []float32, parallel bool) {
	workers := runtime.GOMAXPROCS(0)
	if !parallel || seqLen*inDim*outDim < 65536 || workers <= 1 {
		linearRows(x, 0, seqLen, inDim, outDim, weight, bias, out)
		return
	}
	if seqLen >= workers {
		var wg sync.WaitGroup
		chunk := (seqLen + workers - 1) / workers
		for w := 0; w < workers; w++ {
			start := w * chunk
			if start >= seqLen {
				break
			}
			end := start + chunk
			if end > seqLen {
				end = seqLen
			}
			wg.Add(1)
			go func(s0, s1 int) {
				defer wg.Done()
				linearRows(x, s0, s1, inDim, outDim, weight, bias, out)
			}(start, end)
		}
		wg.Wait()
		return
	}
	var wg sync.WaitGroup
	chunk := (outDim + workers - 1) / workers
	for w := 0; w < workers; w++ {
		oStart := w * chunk
		if oStart >= outDim {
			break
		}
		oEnd := oStart + chunk
		if oEnd > outDim {
			oEnd = outDim
		}
		wg.Add(1)
		go func(o0, o1 int) {
			defer wg.Done()
			linearOutRange(x, seqLen, inDim, outDim, o0, o1, weight, bias, out)
		}(oStart, oEnd)
	}
	wg.Wait()
}

func linearRows(x []float32, sStart, sEnd, inDim, outDim int, weight, bias, out []float32) {
	for s := sStart; s < sEnd; s++ {
		inRow := x[s*inDim : (s+1)*inDim]
		outRow := out[s*outDim : (s+1)*outDim]
		linearOutRangeRow(inRow, inDim, 0, outDim, weight, bias, outRow)
	}
}

func linearOutRange(x []float32, seqLen, inDim, outDim, oStart, oEnd int, weight, bias, out []float32) {
	for s := 0; s < seqLen; s++ {
		inRow := x[s*inDim : (s+1)*inDim]
		outRow := out[s*outDim : (s+1)*outDim]
		linearOutRangeRow(inRow, inDim, oStart, oEnd, weight, bias, outRow)
	}
}

func linearOutRangeRow(inRow []float32, inDim, oStart, oEnd int, weight, bias, outRow []float32) {
	for o := oStart; o < oEnd; o++ {
		wRow := weight[o*inDim : (o+1)*inDim]
		var sum0, sum1, sum2, sum3 float32
		i := 0
		for ; i+3 < inDim; i += 4 {
			sum0 += inRow[i] * wRow[i]
			sum1 += inRow[i+1] * wRow[i+1]
			sum2 += inRow[i+2] * wRow[i+2]
			sum3 += inRow[i+3] * wRow[i+3]
		}
		sum := bias[o] + sum0 + sum1 + sum2 + sum3
		for ; i < inDim; i++ {
			sum += inRow[i] * wRow[i]
		}
		outRow[o] = sum
	}
}

func layerNormInPlace(row, weight, bias []float32, eps float64) {
	n := float64(len(row))
	var mean float64
	for _, v := range row {
		mean += float64(v)
	}
	mean /= n
	var variance float64
	for _, v := range row {
		d := float64(v) - mean
		variance += d * d
	}
	invStd := 1.0 / math.Sqrt(variance/n+eps)
	for i, v := range row {
		normed := (float64(v) - mean) * invStd
		row[i] = float32(normed)*weight[i] + bias[i]
	}
}

func gelu(x float32) float32 {
	fx := float64(x)
	return float32(0.5 * fx * (1.0 + math.Erf(fx/math.Sqrt2)))
}

type safetensorMeta struct {
	DType       string `json:"dtype"`
	Shape       []int  `json:"shape"`
	DataOffsets []int  `json:"data_offsets"`
}

func loadSafetensorsFile(path string) (map[string][]float32, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if len(raw) < 8 {
		return nil, errors.New("semantic: invalid safetensors header")
	}
	headerLen := int(binary.LittleEndian.Uint64(raw[:8]))
	if headerLen <= 0 || 8+headerLen > len(raw) {
		return nil, errors.New("semantic: corrupt safetensors header length")
	}
	var rawHeader map[string]json.RawMessage
	if err := json.Unmarshal(raw[8:8+headerLen], &rawHeader); err != nil {
		return nil, fmt.Errorf("parse safetensors header: %w", err)
	}
	data := raw[8+headerLen:]
	out := make(map[string][]float32, len(rawHeader))
	for name, msg := range rawHeader {
		if name == "__metadata__" {
			continue
		}
		var meta safetensorMeta
		if err := json.Unmarshal(msg, &meta); err != nil {
			return nil, fmt.Errorf("parse tensor %q metadata: %w", name, err)
		}
		if len(meta.DataOffsets) != 2 || meta.DataOffsets[0] < 0 || meta.DataOffsets[1] > len(data) {
			return nil, fmt.Errorf("invalid data_offsets for %q", name)
		}
		slice := data[meta.DataOffsets[0]:meta.DataOffsets[1]]
		switch meta.DType {
		case "F32":
			vals := make([]float32, len(slice)/4)
			for i := range vals {
				vals[i] = math.Float32frombits(binary.LittleEndian.Uint32(slice[i*4:]))
			}
			out[name] = vals
		case "F16":
			vals := make([]float32, len(slice)/2)
			for i := range vals {
				vals[i] = float16ToFloat32(binary.LittleEndian.Uint16(slice[i*2:]))
			}
			out[name] = vals
		case "BF16":
			vals := make([]float32, len(slice)/2)
			for i := range vals {
				vals[i] = math.Float32frombits(uint32(binary.LittleEndian.Uint16(slice[i*2:])) << 16)
			}
			out[name] = vals
		case "I64", "I32", "I16", "I8", "U8", "BOOL":
			// Non-float buffers (e.g., HuggingFace BERT embeddings.position_ids) are not model weights.
			continue
		default:
			return nil, fmt.Errorf("semantic: unsupported tensor dtype %q for %q", meta.DType, name)
		}
	}
	return out, nil
}

func float16ToFloat32(h uint16) float32 {
	sign := uint32(h&0x8000) << 16
	exp := uint32(h&0x7C00) >> 10
	frac := uint32(h & 0x03FF)
	switch exp {
	case 0:
		if frac == 0 {
			return math.Float32frombits(sign)
		}
		for (frac & 0x0400) == 0 {
			frac <<= 1
			exp--
		}
		exp++
		frac &= 0x03FF
		return math.Float32frombits(sign | ((exp + 112) << 23) | (frac << 13))
	case 31:
		return math.Float32frombits(sign | 0x7F800000 | (frac << 13))
	default:
		return math.Float32frombits(sign | ((exp + 112) << 23) | (frac << 13))
	}
}
