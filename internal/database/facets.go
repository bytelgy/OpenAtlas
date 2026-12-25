package database

import (
	"sort"
	"strings"

	"openatlas/internal/model"
)

// LicenseFacets returns fitler options for licenses: unknown (empty), Other, and the
// most common recognized SPDX names. It deliberately does not judge legal validity.
func (s *Store) LicenseFacets() ([]model.FacetValue, error) {
	out := []model.FacetValue{
		{Value: "unknown", Label: "许可未知（GitHub 未识别）", Count: 0},
		{Value: "other", Label: "其他（GitHub 标为 Other）", Count: 0},
	}
	rows, err := s.db.Query(`SELECT license, COUNT(*) AS n FROM repos GROUP BY license ORDER BY n DESC, license COLLATE NOCASE ASC LIMIT 80`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var lic string
		var n int64
		if err := rows.Scan(&lic, &n); err != nil {
			return nil, err
		}
		key := strings.ToLower(strings.TrimSpace(lic))
		switch key {
		case "":
			out[0].Count = n
		case "other":
			out[1].Count = n
		default:
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, model.FacetValue{Value: lic, Label: lic, Count: n})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Keep unknown/other first, then recognized licenses by descending count.
	if len(out) > 2 {
		rest := out[2:]
		sort.SliceStable(rest, func(i, j int) bool {
			if rest[i].Count != rest[j].Count {
				return rest[i].Count > rest[j].Count
			}
			return rest[i].Value < rest[j].Value
		})
	}
	return out, nil
}