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
		if param.ItemsType != "" {
			property["items"] = map[string]interface{}{"type": param.ItemsType}
		}
		if param.AdditionalPropertiesType != "" {
			property["additionalProperties"] = map[string]interface{}{
				"type": param.AdditionalPropertiesType,
			}
		}
		if param.MinProperties > 0 {
			property["minProperties"] = param.MinProperties
		}
		if param.MinLength > 0 {
			property["minLength"] = param.MinLength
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
	if len(schema.RequiredAlternatives) > 0 {
		anyOf := make([]interface{}, 0, len(schema.RequiredAlternatives))
		for _, alternative := range schema.RequiredAlternatives {
			if len(alternative.Required) == 0 && len(alternative.PropertyMinProperties) == 0 {
				continue
			}

			branch := make(map[string]interface{})
			if len(alternative.Required) > 0 {
				branch["required"] = alternative.Required
			}
			if len(alternative.PropertyMinProperties) > 0 {
				branchProperties := make(map[string]interface{})
				for name, minProperties := range alternative.PropertyMinProperties {
					if minProperties > 0 {
						branchProperties[name] = map[string]interface{}{
							"minProperties": minProperties,
						}
					}
				}
				if len(branchProperties) > 0 {
					branch["properties"] = branchProperties
				}
			}
			anyOf = append(anyOf, branch)
		}
		if len(anyOf) > 0 {
			inputSchema["anyOf"] = anyOf
		}
	}

	data, err := json.Marshal(inputSchema)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return data
}
