package server

import (
	"github.com/goccy/go-yaml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOpenAPIReferences 验证各模块契约可解析，且全部本地 JSON Pointer 引用指向实际节点。
func TestOpenAPIReferences(t *testing.T) {
	documents := map[string]map[string]any{}
	for _, name := range []string{"openapi.yaml", "inventory.yaml", "fulfillment.yaml", "channels.yaml", "dictionary.yaml", "access.yaml", "dashboard.yaml"} {
		data, err := os.ReadFile(filepath.Join("../../docs/api", name))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err = yaml.Unmarshal(data, &doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		documents[name] = doc
	}
	var walk func(string, any)
	walk = func(file string, value any) {
		switch node := value.(type) {
		case map[string]any:
			if pointer, ok := node["$ref"].(string); ok {
				parts := strings.SplitN(pointer, "#", 2)
				targetFile := file
				if parts[0] != "" {
					targetFile = parts[0]
					targetFile = strings.TrimPrefix(targetFile, "./")
				}
				var target any = documents[targetFile]
				if len(parts) != 2 || target == nil {
					t.Fatalf("无效引用 %s: %s", file, pointer)
				}
				for _, segment := range strings.Split(strings.TrimPrefix(parts[1], "/"), "/") {
					key := strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~")
					object, ok := target.(map[string]any)
					if !ok {
						t.Fatalf("引用非对象 %s", pointer)
					}
					target, ok = object[key]
					if !ok {
						t.Fatalf("引用不存在 %s: %s", file, pointer)
					}
				}
			}
			for _, child := range node {
				walk(file, child)
			}
		case []any:
			for _, child := range node {
				walk(file, child)
			}
		}
	}
	for file, doc := range documents {
		walk(file, doc)
	}
}
