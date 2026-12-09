//go:build js && wasm

package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/zhoushoujianwork/schlayout/pkg/layout"
)

const version = "0.5.0"

type wasmEnvelope struct {
	OK    bool                 `json:"ok"`
	Data  *layout.PlanResponse `json:"data,omitempty"`
	Error string               `json:"error,omitempty"`
}

func planScene(_ js.Value, args []js.Value) any {
	marshal := func(env wasmEnvelope) string {
		b, err := json.Marshal(env)
		if err != nil {
			return `{"ok":false,"error":"marshal failed"}`
		}
		return string(b)
	}
	if len(args) < 1 || args[0].Type() != js.TypeString {
		return marshal(wasmEnvelope{OK: false, Error: "schlayoutPlan(sceneJSON, optionsJSON?) requires sceneJSON string"})
	}
	opts := layout.DefaultPlanOptions()
	if len(args) >= 2 && args[1].Type() == js.TypeString && args[1].String() != "" {
		if err := json.Unmarshal([]byte(args[1].String()), &opts); err != nil {
			return marshal(wasmEnvelope{OK: false, Error: "invalid optionsJSON: " + err.Error()})
		}
	}
	resp, err := layout.PlanBytes([]byte(args[0].String()), opts)
	if err != nil {
		return marshal(wasmEnvelope{OK: false, Error: err.Error()})
	}
	return marshal(wasmEnvelope{OK: true, Data: resp})
}

func listTemplates(_ js.Value, _ []js.Value) any {
	b, err := json.Marshal(layout.BuiltinTemplates())
	if err != nil {
		return "[]"
	}
	return string(b)
}

func main() {
	js.Global().Set("schlayoutVersion", version)
	js.Global().Set("schlayoutPlan", js.FuncOf(planScene))
	js.Global().Set("schlayoutTemplates", js.FuncOf(listTemplates))
	select {}
}
