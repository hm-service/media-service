package httpapi

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"

	"hiromuraki.dev/media-service/i18n"
)

// functionsJSON is the discovery catalog stored as an embedded JSON resource.
//
//go:embed functions.json
var functionsJSON []byte

func (s *Server) handleFunctions(w http.ResponseWriter, r *http.Request) {
	body, err := localizedFunctions(i18n.Negotiate(r.Header.Get("Accept-Language")))
	if err != nil {
		s.logger.Error("localize function catalog", "error", err)
		writeProblem(w, r, http.StatusInternalServerError, "error.internal")
		return
	}
	writeJSONResponse(w, body)
}

// localizedFunctions resolves the human-readable descriptions in the embedded
// catalog. Names, paths, inputs and output types stay defined in functions.json.
func localizedFunctions(lang i18n.Language) ([]byte, error) {
	var doc struct {
		Functions []map[string]any `json:"functions"`
	}
	if err := json.Unmarshal(functionsJSON, &doc); err != nil {
		return nil, fmt.Errorf("decode embedded functions.json: %w", err)
	}

	for _, function := range doc.Functions {
		descriptionKey, ok := function["descriptionKey"].(string)
		if !ok {
			return nil, fmt.Errorf("function %v has no descriptionKey", function["name"])
		}
		delete(function, "descriptionKey")
		function["description"] = i18n.T(lang, descriptionKey)

		inputs, _ := function["input"].(map[string]any)
		for _, raw := range inputs {
			input, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			key, ok := input["descriptionKey"].(string)
			if !ok {
				continue
			}
			delete(input, "descriptionKey")
			input["description"] = i18n.T(lang, key)
		}
	}

	return json.Marshal(doc)
}
