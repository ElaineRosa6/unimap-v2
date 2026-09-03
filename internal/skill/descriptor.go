package skill

import "encoding/json"

// ToolDescriptor is the protocol-neutral description shared by Skill
// transports. A transport can map these fields to its own tool-list envelope
// without rebuilding schemas or version metadata.
type ToolDescriptor struct {
	Name        string
	Description string
	Version     string
	InputSchema json.RawMessage
}

// DescribeSkill builds a transport-neutral descriptor for a Skill.
func DescribeSkill(sk Skill) ToolDescriptor {
	if sk == nil {
		return ToolDescriptor{}
	}
	return ToolDescriptor{
		Name:        sk.Name(),
		Description: sk.Description(),
		Version:     sk.Version(),
		InputSchema: BuildInputSchema(sk.GetSchema()),
	}
}

// BuildInputSchema converts the internal Skill schema to JSON Schema used by
// the existing REST API and future protocol adapters.
func BuildInputSchema(schema SkillSchema) json.RawMessage {
	properties := make(map[string]interface{}, len(schema.Parameters))
	required := make([]string, 0)

	for _, param := range schema.Parameters {
		property := map[string]interface{}{
			"type":        param.Type,
			"description": param.Description,
		}
		if param.Default != nil {
			property["default"] = param.Default
		}
		properties[param.Name] = property
		if param.Required {
			required = append(required, param.Name)
		}
	}

	inputSchema := map[string]interface{}{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		inputSchema["required"] = required
	}

	data, err := json.Marshal(inputSchema)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return data
}
