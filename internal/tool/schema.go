package tool

import (
	"encoding/json"

	"github.com/invopop/jsonschema"
)

// SchemaFrom 从 Go struct(依据 jsonschema / json tag)生成工具输入的 JSON Schema。
// 必填字段由 jsonschema tag 的 required 标记决定。
func SchemaFrom(v any) json.RawMessage {
	r := jsonschema.Reflector{
		RequiredFromJSONSchemaTags: true,
		DoNotReference:             true, // 生成扁平 schema(无 $ref),便于提取 properties
	}
	s := r.Reflect(v)
	b, err := s.MarshalJSON()
	if err != nil {
		// 生成失败时回退为最简 object schema,不阻断工具注册。
		return json.RawMessage(`{"type":"object"}`)
	}
	return b
}
