package gateway

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

func decodeOpenAIEmbeddingRequest(raw map[string]any, requestedModel string) (*CanonicalEmbeddingRequest, error) {
	req := &CanonicalEmbeddingRequest{
		RequestedModel: requestedModel,
	}
	if dim := int(int64Field(raw, "dimensions")); dim > 0 {
		req.Dimensions = &dim
	}
	switch inp := raw["input"].(type) {
	case string:
		req.Inputs = []string{inp}
	case []any:
		if len(inp) == 0 {
			return nil, fmt.Errorf("input array cannot be empty")
		}
		req.IsBatch = len(inp) > 1
		for _, item := range inp {
			switch x := item.(type) {
			case string:
				req.Inputs = append(req.Inputs, x)
			default:
				req.UnsupportedFeatures = append(req.UnsupportedFeatures, UnsupportedFeature{
					Name:   "token_id_embedding_input",
					Detail: "integer token-ID embedding arrays cannot be cross-translated to Gemini",
				})
			}
		}
	default:
		return nil, fmt.Errorf("input field is required")
	}
	return req, nil
}

func decodeGeminiEmbeddingRequest(raw map[string]any, requestedModel string, action string) (*CanonicalEmbeddingRequest, error) {
	req := &CanonicalEmbeddingRequest{
		RequestedModel: requestedModel,
		IsBatch:        action == ":batchEmbedContents",
	}

	extractPartsText := func(content map[string]any) string {
		parts, _ := content["parts"].([]any)
		var sb strings.Builder
		for _, p := range parts {
			if pm, ok := p.(map[string]any); ok {
				if txt := strField(pm, "text"); txt != "" {
					if sb.Len() > 0 {
						sb.WriteString("\n")
					}
					sb.WriteString(txt)
				}
			}
		}
		return sb.String()
	}

	if req.IsBatch {
		reqs, ok := raw["requests"].([]any)
		if !ok || len(reqs) == 0 {
			return nil, fmt.Errorf("requests array is required for batchEmbedContents")
		}
		for _, item := range reqs {
			rm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if content, ok := rm["content"].(map[string]any); ok {
				req.Inputs = append(req.Inputs, extractPartsText(content))
			}
			if req.Dimensions == nil {
				if dim := int(int64Field(rm, "outputDimensionality")); dim > 0 {
					req.Dimensions = &dim
				}
			}
		}
	} else {
		content, ok := raw["content"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("content field is required for embedContent")
		}
		req.Inputs = []string{extractPartsText(content)}
		if dim := int(int64Field(raw, "outputDimensionality")); dim > 0 {
			req.Dimensions = &dim
		}
	}

	return req, nil
}

func encodeOpenAIEmbeddingRequest(req *CanonicalEmbeddingRequest) ([]byte, error) {
	out := map[string]any{
		"model": req.UpstreamModel,
	}
	if len(req.Inputs) == 1 {
		out["input"] = req.Inputs[0]
	} else {
		out["input"] = req.Inputs
	}
	if req.Dimensions != nil && *req.Dimensions > 0 {
		out["dimensions"] = *req.Dimensions
	}
	return json.Marshal(out)
}

func encodeGeminiEmbeddingRequest(req *CanonicalEmbeddingRequest) (action string, body []byte, err error) {
	modelPath := "models/" + req.UpstreamModel
	if len(req.Inputs) <= 1 {
		text := ""
		if len(req.Inputs) == 1 {
			text = req.Inputs[0]
		}
		out := map[string]any{
			"model": modelPath,
			"content": map[string]any{
				"parts": []map[string]any{{"text": text}},
			},
		}
		if req.Dimensions != nil && *req.Dimensions > 0 {
			out["outputDimensionality"] = *req.Dimensions
		}
		b, err := json.Marshal(out)
		return ":embedContent", b, err
	}

	reqs := make([]map[string]any, 0, len(req.Inputs))
	for _, txt := range req.Inputs {
		entry := map[string]any{
			"model": modelPath,
			"content": map[string]any{
				"parts": []map[string]any{{"text": txt}},
			},
		}
		if req.Dimensions != nil && *req.Dimensions > 0 {
			entry["outputDimensionality"] = *req.Dimensions
		}
		reqs = append(reqs, entry)
	}
	b, err := json.Marshal(map[string]any{"requests": reqs})
	return ":batchEmbedContents", b, err
}

func decodeOpenAIEmbeddingResponse(body []byte, requestedModel string) (CanonicalEmbeddingResponse, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return CanonicalEmbeddingResponse{}, err
	}
	res := CanonicalEmbeddingResponse{Model: requestedModel}
	if data, ok := raw["data"].([]any); ok {
		for _, item := range data {
			dm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			vecRaw, _ := dm["embedding"].([]any)
			vec := make([]float64, 0, len(vecRaw))
			for _, f := range vecRaw {
				if num, ok := f.(float64); ok {
					vec = append(vec, num)
				}
			}
			res.Vectors = append(res.Vectors, vec)
		}
	}
	u := ParseNonStreamingUsage(domain.ProtocolOpenAIEmbeddings, body)
	res.Usage = u.Tokens
	res.UsageKnown = u.Known
	return res, nil
}

func decodeGeminiEmbeddingResponse(body []byte, requestedModel string) (CanonicalEmbeddingResponse, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return CanonicalEmbeddingResponse{}, err
	}
	res := CanonicalEmbeddingResponse{Model: requestedModel}
	parseVec := func(emb map[string]any) []float64 {
		vals, _ := emb["values"].([]any)
		vec := make([]float64, 0, len(vals))
		for _, v := range vals {
			if f, ok := v.(float64); ok {
				vec = append(vec, f)
			}
		}
		return vec
	}
	if emb, ok := raw["embedding"].(map[string]any); ok {
		res.Vectors = [][]float64{parseVec(emb)}
	} else if embs, ok := raw["embeddings"].([]any); ok {
		for _, item := range embs {
			if em, ok := item.(map[string]any); ok {
				res.Vectors = append(res.Vectors, parseVec(em))
			}
		}
	}
	u := ParseNonStreamingUsage(domain.ProtocolGeminiEmbeddings, body)
	res.Usage = u.Tokens
	res.UsageKnown = u.Known
	return res, nil
}

func encodeOpenAIEmbeddingResponse(res CanonicalEmbeddingResponse, requestedModel string) ([]byte, error) {
	data := make([]map[string]any, 0, len(res.Vectors))
	for i, vec := range res.Vectors {
		data = append(data, map[string]any{
			"object":    "embedding",
			"index":     i,
			"embedding": vec,
		})
	}
	tok := res.Usage.EmbeddingTokens
	if tok == 0 {
		tok = res.Usage.TotalTokens
	}
	return json.Marshal(map[string]any{
		"object": "list",
		"data":   data,
		"model":  requestedModel,
		"usage": map[string]any{
			"prompt_tokens": tok,
			"total_tokens":  tok,
		},
	})
}

func encodeGeminiEmbeddingResponse(res CanonicalEmbeddingResponse, isBatch bool) ([]byte, error) {
	if isBatch {
		embs := make([]map[string]any, 0, len(res.Vectors))
		for _, vec := range res.Vectors {
			embs = append(embs, map[string]any{"values": vec})
		}
		return json.Marshal(map[string]any{"embeddings": embs})
	}
	var values []float64
	if len(res.Vectors) > 0 {
		values = res.Vectors[0]
	} else {
		values = []float64{}
	}
	return json.Marshal(map[string]any{
		"embedding": map[string]any{"values": values},
	})
}
