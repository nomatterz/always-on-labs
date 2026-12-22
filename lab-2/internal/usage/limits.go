package usage

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Limit is how much one model may be used. Zero means unlimited.
type Limit struct {
	RequestsPerMinute int `json:"requests_per_minute" jsonschema:"0 means unlimited"`
	TokensPerMinute   int `json:"tokens_per_minute" jsonschema:"0 means unlimited"`
	RequestsPerDay    int `json:"requests_per_day" jsonschema:"0 means unlimited"`
}

// Limits holds the limit of each model, with * for all others. It is a flag.Value
// written as "model=rpm:10,tpm:200000,rpd:500", with spaces between models.
type Limits map[string]Limit

func (l Limits) of(model string) Limit {
	if limit, ok := l[model]; ok {
		return limit
	}
	return l["*"]
}

func (l Limits) String() string {
	var all []string
	for _, model := range slices.Sorted(maps.Keys(l)) {
		m := l[model]
		all = append(all, fmt.Sprintf("%s=rpm:%d,tpm:%d,rpd:%d", model, m.RequestsPerMinute, m.TokensPerMinute, m.RequestsPerDay))
	}
	return strings.Join(all, " ")
}

// Set replaces the limits of the models in s and keeps those of others.
func (l Limits) Set(s string) error {
	for _, entry := range strings.Fields(s) {
		model, values, ok := strings.Cut(entry, "=")
		if !ok || model == "" {
			return fmt.Errorf("%q is not like model=rpm:10,tpm:200000,rpd:500", entry)
		}
		var limit Limit
		for _, v := range strings.Split(values, ",") {
			name, number, _ := strings.Cut(v, ":")
			n, err := strconv.Atoi(number)
			if err != nil || n < 0 {
				return fmt.Errorf("%q needs a number, such as rpm:10", v)
			}
			switch name {
			case "rpm":
				limit.RequestsPerMinute = n
			case "tpm":
				limit.TokensPerMinute = n
			case "rpd":
				limit.RequestsPerDay = n
			default:
				return fmt.Errorf("unknown limit %q, use rpm, tpm or rpd", name)
			}
		}
		l[model] = limit
	}
	return nil
}
