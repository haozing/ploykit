package app

import "encoding/json"

// ParsePlanLimits decodes plan.limits JSONB into its integer entries. The
// limits object is an open KV shared with other readers: quota reads
// "limit_mode" as a string ("hard" / "soft") and excludes it from quota
// dimensions. A direct json.Unmarshal into map[string]int fails on that
// string key and would otherwise drop every numeric limit (prices, quota
// dimensions, metered pricing) from the plan. Non-integer values are
// configuration, not numeric limits; only a malformed JSON payload is an
// error.
func ParsePlanLimits(raw []byte) (map[string]int, error) {
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	limits := make(map[string]int, len(entries))
	for k, v := range entries {
		var n int
		if err := json.Unmarshal(v, &n); err == nil {
			limits[k] = n
		}
	}
	return limits, nil
}
