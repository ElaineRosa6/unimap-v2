package config

// Slot 是"一个凭据槽位"在配置层的唯一解释：稳定 id、Key，以及归属信息。
//
// 每个集成都写成同一件事——`api_key` 单值是语法糖，等价于列表里的第一项；
// 字段留空时按 `<集成>#<序号>` 生成 id，填了就按填的来（跨重启保持不变，
// 池子的冷却记忆因此认得出同一把 Key）。
type Slot struct {
	ID         string
	APIKey     string
	Email      string
	Account    string
	QuotaGroup string
}

// LegacySlotID 是集成级 `api_key` 字段对应的槽位 id。它与
// credentials.LegacyCredentialID 同一套拼法，但这里不依赖那个包：
// 配置层要能独立回答"这个槽位是谁"。
func LegacySlotID(integration string) string { return integration + "#legacy" }

// ResolveSlots 按"集成级 api_key 在前、credentials 列表按书写顺序在后"整理槽位，
// 并丢掉空槽位：留一个空 api_key 再靠 credentials 提供凭据是允许的写法，空槽位
// 不该被当成"第一把 Key"。
//
// 这是全项目唯一的槽位解析规则；适配器不再各自实现一遍，也就不会出现两套顺序。
func ResolveSlots(integration, apiKey, email, quotaGroup string, listed []Credential) []Slot {
	slots := make([]Slot, 0, len(listed)+1)
	if apiKey != "" {
		slots = append(slots, Slot{
			ID:         LegacySlotID(integration),
			APIKey:     apiKey,
			Email:      email,
			QuotaGroup: quotaGroup,
		})
	}
	for index, item := range listed {
		if item.APIKey == "" {
			continue
		}
		id := item.ID
		if id == "" {
			id = SlotID(integration, index)
		}
		slots = append(slots, Slot{
			ID:         id,
			APIKey:     item.APIKey,
			Email:      item.Email,
			Account:    item.Account,
			QuotaGroup: item.QuotaGroup,
		})
	}
	return slots
}

// SlotID 是列表里第 index 项的默认槽位 id。
func SlotID(integration string, index int) string {
	return integration + "#" + itoa(index)
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 4)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
