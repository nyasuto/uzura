package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nyasuto/uzura/internal/dom"
	"github.com/nyasuto/uzura/internal/js"
	"github.com/nyasuto/uzura/internal/page"
)

// InputDomain handles CDP Input domain methods.
type InputDomain struct {
	*pageState
	pressedMu sync.Mutex
	pressed   *dom.Element // where the left button went down
}

func newInputDomain(s *pageState) *InputDomain {
	return &InputDomain{pageState: s}
}

// Register adds Input domain handlers to the registry.
func (d *InputDomain) Register(r HandlerRegistry) {
	r.HandleSession("Input.dispatchMouseEvent", d.dispatchMouseEvent)
}

// dispatchMouseEvent clicks the element whose box the client got from the page
// (see js.WithBoxes). Movements, the wheel and other buttons have no effect.
func (d *InputDomain) dispatchMouseEvent(sess *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		Type   string  `json:"type"`
		X      float64 `json:"x"`
		Y      float64 `json:"y"`
		Button string  `json:"button"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	navigated := false
	if p.Button == "left" && (p.Type == "mousePressed" || p.Type == "mouseReleased") {
		ctx, cancel := context.WithTimeout(sess.ctx, 30*time.Second)
		defer cancel()
		var err error
		navigated, err = d.page.Run(ctx, page.SettleTime, func(vm *js.VM) error {
			el := vm.ElementAt(p.X, p.Y)
			if el == nil {
				return fmt.Errorf("no element at (%g, %g): there is no layout, so only points from getBoundingClientRect or getClientRects can be clicked", p.X, p.Y)
			}
			if p.Type == "mousePressed" {
				return d.press(ctx, vm, el)
			}
			return d.release(ctx, vm, el)
		})
		if err != nil {
			return nil, nil, err
		}
	}

	var events []Event
	if navigated {
		events = d.navigationEvents()
	}
	r, err := json.Marshal(struct{}{})
	return r, events, err
}

func (d *InputDomain) press(ctx context.Context, vm *js.VM, el *dom.Element) error {
	d.pressedMu.Lock()
	d.pressed = el
	d.pressedMu.Unlock()
	return vm.DispatchMouse(ctx, el, "mousedown")
}

func (d *InputDomain) release(ctx context.Context, vm *js.VM, el *dom.Element) error {
	d.pressedMu.Lock()
	pressed := d.pressed
	d.pressed = nil
	d.pressedMu.Unlock()

	if err := vm.DispatchMouse(ctx, el, "mouseup"); err != nil || el != pressed {
		return err
	}
	err := vm.Click(ctx, el)
	// A real click on a disabled button or in an incomplete form is no error.
	var invalid *js.ValidationError
	if errors.Is(err, js.ErrDisabled) || errors.As(err, &invalid) {
		return nil
	}
	return err
}
