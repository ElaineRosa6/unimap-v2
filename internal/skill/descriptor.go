package skill

import "encoding/json"

// ToolDescriptor is the protocol-neutral description shared by Skill
// transports. A transport can map these fields to its own tool-list envelope
// without rebuilding schemas or version metadata.
type ToolDescriptor struct {
	Name         string
	Description  string
	Version      string
	InputSchema  json.RawMessage
	OutputSchema json.RawMessage
}

// DescribeSkill builds a transport-neutral descriptor for a Skill.
func DescribeSkill(sk Skill) ToolDescriptor {
	if sk == nil {
		return ToolDescriptor{}
	}
	return ToolDescriptor{
		Name:         sk.Name(),
		Description:  sk.Description(),
		Version:      sk.Version(),
		InputSchema:  BuildInputSchema(sk.GetSchema()),
		OutputSchema: BuildOutputSchema(sk.GetSchema()),
	}
}

// BuildOutputSchema 把技能的 Returns 定义转成 JSON Schema。没有 Returns 定义
// 的技能返回 nil，调用方据此不发 outputSchema，而不是发一个空壳。
func BuildOutputSchema(schema SkillSchema) json.RawMessage {
	output := make(map[string]interface{}, 4)
	if schema.Returns.Type != "" {
		output["type"] = schema.Returns.Type
	}
	if schema.Returns.Description != "" {
		output["description"] = schema.Returns.Description
	}
	if len(schema.Returns.Properties) > 0 {
		output["properties"] = schema.Returns.Properties
	}
	if len(schema.Returns.Required) > 0 {
		output["required"] = schema.Returns.Required
	}
	if len(output) == 0 {
		return nil
	}

	data, err := json.Marshal(output)
	if err != nil {
		return nil
	}
	return data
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
			items := map[string]interface{}{"type": param.ItemsType}
			if len(param.ItemsProperties) > 0 {
				items["properties"] = param.ItemsProperties
			}
			if len(param.ItemsRequired) > 0 {
				items["required"] = param.ItemsRequired
			}
			property["items"] = items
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
		if param.MaxLength > 0 {
			property["maxLength"] = param.MaxLength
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
