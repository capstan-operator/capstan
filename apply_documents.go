package operator

import (
	"bytes"
	"errors"
	"io"
	"os"

	"github.com/capstan-operator/capstan/internal/diag"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

func readDocuments(path string) ([]map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &diag.Diagnostic{Message: "cannot read " + path, Cause: err}
	}
	decoder := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	var docs []map[string]any
	for {
		var doc map[string]any
		if err := decoder.Decode(&doc); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, &diag.Diagnostic{Message: path + " is not valid YAML", Cause: err}
		}
		if len(doc) > 0 {
			docs = append(docs, doc)
		}
	}
	if len(docs) == 0 {
		return nil, &diag.Diagnostic{Message: path + " has no object"}
	}

	return docs, nil
}
