package layout

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const TemplateSchema = "schlayout.template/v1"

// LayoutTemplate declaratively encodes an engineer's schematic layout habit.
// Safety invariants (5-grid alignment, zero overlap, title-block keepout, and
// netlist equivalence) always hold regardless of template choice.
type LayoutTemplate struct {
	Schema                string  `json:"schema"`
	ID                    string  `json:"id"`
	Name                  string  `json:"name"`
	NameZh                string  `json:"nameZh"`
	Description           string  `json:"description"`
	DescriptionZh         string  `json:"descriptionZh"`
	SheetMode             string  `json:"sheetMode"`             // multi-zone | compact-mixed | single-function
	WiringPolicy          string  `json:"wiringPolicy"`          // decouple-all | hybrid-threshold | minimal-labels
	MaxDirectWireSpan     float64 `json:"maxDirectWireSpan"`     // max bbox span for keeping direct orthogonal wires
	MaxDirectWirePins     int     `json:"maxDirectWirePins"`     // max pin count per direct-routed net (0 = unlimited)
	Density               string  `json:"density"`               // compact | balanced | spacious
	ZoneFrameStyle        string  `json:"zoneFrameStyle"`        // labeled-box | subtle-tint | none
	Grouping              string  `json:"grouping"`              // core-peripheral | single-cluster
	MaxSingleClusterParts int     `json:"maxSingleClusterParts"` // auto-merge threshold for compact-mixed
}

// BuiltinTemplates returns the 4 first-class schematic layout templates covering
// the main hardware engineering habits.
func BuiltinTemplates() []LayoutTemplate {
	return []LayoutTemplate{
		{
			Schema:            TemplateSchema,
			ID:                "modular-decoupled",
			Name:              "Modular · Label-Decoupled",
			NameZh:            "标准分区 · 全标签拆外围",
			Description:       "Auto-grouped functional zones with labeled boxes and all cross-part signal wires decoupled into clean net ports. Best for dense MCUs and messy AI schematics.",
			DescriptionZh:     "按核心与外围自动划分区框，跨器件信号全解耦为整洁网络端口，最适合大引脚 MCU 与 AI 乱图治理。",
			SheetMode:         "multi-zone",
			WiringPolicy:      "decouple-all",
			MaxDirectWireSpan: 0,
			MaxDirectWirePins: 0,
			Density:           "balanced",
			ZoneFrameStyle:    "labeled-box",
			Grouping:          "core-peripheral",
		},
		{
			Schema:            TemplateSchema,
			ID:                "direct-wire-local",
			Name:              "Minimal Labels · Direct Wire",
			NameZh:            "少标签 · 就近直连",
			Description:       "Keeps local intra-zone signals (crystals, RC resets, LED drivers) routed with clean orthogonal direct wires to minimize net labels, using flags mainly for power/GND.",
			DescriptionZh:     "尽可能减少网络标签，同区关联器件（晶振/复位/LED等）就近用正交直连导线连接，仅电源与地及远距跨区用标签。",
			SheetMode:         "multi-zone",
			WiringPolicy:      "minimal-labels",
			MaxDirectWireSpan: 850,
			MaxDirectWirePins: 6,
			Density:           "balanced",
			ZoneFrameStyle:    "subtle-tint",
			Grouping:          "core-peripheral",
		},
		{
			Schema:                TemplateSchema,
			ID:                    "compact-mixed",
			Name:                  "Compact · Mixed Single Sheet",
			NameZh:                "紧凑混排 · 简单电路精简页",
			Description:           "Tightens margins, gutters, and headers, merging simple circuits into a compact mixed layout with short direct wires and minimal framing.",
			DescriptionZh:         "适合不复杂的单页电路：收紧边距与间距、去冗框、简单电路合并紧凑混排并保留短距直连线。",
			SheetMode:             "compact-mixed",
			WiringPolicy:          "hybrid-threshold",
			MaxDirectWireSpan:     450,
			MaxDirectWirePins:     3,
			Density:               "compact",
			ZoneFrameStyle:        "subtle-tint",
			Grouping:              "single-cluster",
			MaxSingleClusterParts: 10,
		},
		{
			Schema:            TemplateSchema,
			ID:                "single-function-page",
			Name:              "Single-Function Hero Page",
			NameZh:            "一页一功能 · 聚焦规范页",
			Description:       "Clean frameless hierarchical sub-sheet focused on one functional block with generous breathing room and local direct wires.",
			DescriptionZh:     "面向多页分层原理图的单功能子页（如纯电源页/纯主控页）：无多余外框、留白舒展、局部直连清晰可读。",
			SheetMode:         "single-function",
			WiringPolicy:      "hybrid-threshold",
			MaxDirectWireSpan: 550,
			MaxDirectWirePins: 4,
			Density:           "spacious",
			ZoneFrameStyle:    "none",
			Grouping:          "core-peripheral",
		},
	}
}

// LookupTemplate finds a built-in template by ID (case-insensitive).
func LookupTemplate(id string) (LayoutTemplate, bool) {
	needle := strings.ToLower(strings.TrimSpace(id))
	if needle == "" {
		needle = "modular-decoupled"
	}
	for _, t := range BuiltinTemplates() {
		if strings.ToLower(t.ID) == needle {
			return t, true
		}
	}
	return LayoutTemplate{}, false
}

// LoadTemplateFile loads and validates a custom schlayout.template/v1 JSON file.
func LoadTemplateFile(path string) (LayoutTemplate, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return LayoutTemplate{}, fmt.Errorf("read template %q: %w", path, err)
	}
	var t LayoutTemplate
	if err := json.Unmarshal(raw, &t); err != nil {
		return LayoutTemplate{}, fmt.Errorf("parse template %q: %w", path, err)
	}
	if err := ValidateTemplate(t); err != nil {
		return LayoutTemplate{}, err
	}
	return t, nil
}

// ValidateTemplate checks that a template uses known enum values.
func ValidateTemplate(t LayoutTemplate) error {
	if t.Schema != "" && t.Schema != TemplateSchema {
		return fmt.Errorf("template schema %q is not %s", t.Schema, TemplateSchema)
	}
	switch t.SheetMode {
	case "multi-zone", "compact-mixed", "single-function":
	default:
		return fmt.Errorf("invalid sheetMode %q", t.SheetMode)
	}
	switch t.WiringPolicy {
	case "decouple-all", "hybrid-threshold", "minimal-labels":
	default:
		return fmt.Errorf("invalid wiringPolicy %q", t.WiringPolicy)
	}
	switch t.Density {
	case "compact", "balanced", "spacious":
	default:
		return fmt.Errorf("invalid density %q", t.Density)
	}
	switch t.ZoneFrameStyle {
	case "labeled-box", "subtle-tint", "none":
	default:
		return fmt.Errorf("invalid zoneFrameStyle %q", t.ZoneFrameStyle)
	}
	switch t.Grouping {
	case "core-peripheral", "single-cluster":
	default:
		return fmt.Errorf("invalid grouping %q", t.Grouping)
	}
	return nil
}

func (t LayoutTemplate) partitionOpts() partitionOpts {
	base := defaultPartitionOpts()
	switch t.Density {
	case "compact":
		return partitionOpts{
			Margin:    18,
			Gutter:    10,
			TitleBand: 16,
			NoteBand:  8,
		}
	case "spacious":
		noteBand := 24.0
		titleBand := 32.0
		if t.ZoneFrameStyle == "none" {
			// Frameless single-function sheets don't need an in-frame bottom note band.
			noteBand = 12
			titleBand = 20
		}
		return partitionOpts{
			Margin:    30,
			Gutter:    16,
			TitleBand: titleBand,
			NoteBand:  noteBand,
		}
	default: // balanced
		return partitionOpts{
			Margin:    base.Margin,
			Gutter:    base.Gutter,
			TitleBand: 30,
			NoteBand:  22,
		}
	}
}
