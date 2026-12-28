package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/js"
)

// promisePoll is how often an awaited promise is looked at.
const promisePoll = 10 * time.Millisecond

var promiseType = reflect.TypeFor[*goja.Promise]()

// errContextDestroyed has the message that clients expect when the page
// navigates while they wait for a script.
var errContextDestroyed = errors.New("Inspected target navigated or closed") //nolint:staticcheck // wording of the protocol

// outcome is the result of running a script for the client.
type outcome struct {
	result RemoteObject
	thrown string  // message of the exception, or ""
	events []Event // tell the client about a navigation the script caused
}

// run executes script in the page, optionally waits for the promise that it
// returns, and performs a navigation that it asked for.
func (d *RuntimeDomain) run(ctx context.Context, await, byValue bool, script func(*js.VM) (goja.Value, error)) (outcome, error) {
	var out outcome
	var owner *js.VM
	var promise *goja.Promise
	done := false

	finish := func(v goja.Value) (err error) {
		done = true
		if byValue {
			out.result, err = d.objects.Copy(owner, v)
			return err
		}
		out.result = d.objects.Reference(owner, v)
		return nil
	}
	check := func() error {
		switch promise.State() {
		case goja.PromiseStateFulfilled:
			return finish(promise.Result())
		case goja.PromiseStateRejected:
			done, out.thrown = true, owner.Describe(promise.Result())
		}
		return nil
	}
	start := func(vm *js.VM) error {
		owner = vm
		var v goja.Value
		err := vm.Guard(ctx, func() (err error) {
			v, err = script(vm)
			return err
		})
		var exception *js.ScriptError
		if errors.As(err, &exception) || isSyntaxError(err) {
			done, out.thrown = true, err.Error()
			return nil
		}
		if err != nil {
			return err
		}
		return vm.GuardPage(ctx, func() error {
			// Only a promise may be exported, see js.VM.ToJSON.
			if obj, ok := v.(*goja.Object); ok && await && obj.ExportType() == promiseType {
				promise, _ = obj.Export().(*goja.Promise)
				return check()
			}
			return finish(v)
		})
	}
	poll := func(vm *js.VM) error {
		if vm != owner {
			return errContextDestroyed
		}
		return vm.GuardPage(ctx, check)
	}

	for step := start; ; step = poll {
		// Other requests use the page while this one waits for the promise.
		navigated, err := d.page.Run(ctx, 0, step)
		if errors.Is(err, js.ErrDocumentGone) {
			err = errContextDestroyed
		}
		if navigated {
			out.events = d.navigationEvents()
			if !done {
				err = errContextDestroyed
			}
		}
		if err != nil || done {
			return out, err
		}
		select {
		case <-ctx.Done():
			return out, ctx.Err()
		case <-time.After(promisePoll):
		}
	}
}

func (d *RuntimeDomain) evaluate(sess *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		Expression    string `json:"expression"`
		ReturnByValue bool   `json:"returnByValue"`
		AwaitPromise  bool   `json:"awaitPromise"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	out, err := d.run(sess.ctx, p.AwaitPromise, p.ReturnByValue, func(vm *js.VM) (goja.Value, error) {
		return evalSource(vm, p.Expression)
	})
	if err != nil {
		return nil, out.events, err
	}
	if out.thrown != "" {
		evt := d.makeExceptionThrownEvent(d.buildExceptionDetails(out.thrown))
		if evt != nil {
			out.events = append([]Event{*evt}, out.events...)
		}
	}
	r, err := json.Marshal(d.evaluationResult(out))
	return r, out.events, err
}

func (d *RuntimeDomain) callFunctionOn(sess *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		FunctionDeclaration string `json:"functionDeclaration"`
		ObjectID            string `json:"objectId"`
		Arguments           []struct {
			Value          json.RawMessage `json:"value"` // nil if missing, unlike null
			Unserializable string          `json:"unserializableValue"`
			ObjectID       string          `json:"objectId"`
		} `json:"arguments"`
		ReturnByValue bool `json:"returnByValue"`
		AwaitPromise  bool `json:"awaitPromise"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}

	ids := []string{p.ObjectID}
	for _, arg := range p.Arguments {
		ids = append(ids, arg.ObjectID)
	}
	if err := d.awaitObjects(sess.ctx, ids...); err != nil {
		return nil, nil, err
	}

	out, err := d.run(sess.ctx, p.AwaitPromise, p.ReturnByValue, func(vm *js.VM) (goja.Value, error) {
		this := goja.Undefined()
		if p.ObjectID != "" {
			var err error
			if this, err = d.objects.Value(vm, p.ObjectID); err != nil {
				return nil, err
			}
		}
		args := make([]goja.Value, len(p.Arguments))
		for i, arg := range p.Arguments {
			args[i] = goja.Undefined()
			switch {
			case arg.ObjectID != "":
				var err error
				if args[i], err = d.objects.Value(vm, arg.ObjectID); err != nil {
					return nil, fmt.Errorf("argument: %w", err)
				}
			case arg.Unserializable != "":
				var err error
				if args[i], err = vm.EvalRaw(arg.Unserializable); err != nil {
					return nil, err
				}
			case arg.Value != nil:
				var err error
				if args[i], err = vm.EvalRaw("(" + string(arg.Value) + ")"); err != nil {
					return nil, err
				}
			}
		}
		v, err := evalSource(vm, "("+p.FunctionDeclaration+"\n)")
		if err != nil {
			return nil, err
		}
		fn, ok := goja.AssertFunction(v)
		if !ok {
			return nil, errors.New("functionDeclaration is not a function")
		}
		return fn(this, args...)
	})
	if err != nil {
		return nil, out.events, err
	}
	r, err := json.Marshal(d.evaluationResult(out))
	return r, out.events, err
}

func (d *RuntimeDomain) evaluationResult(out outcome) map[string]interface{} {
	if out.thrown == "" {
		return map[string]interface{}{"result": out.result}
	}
	return map[string]interface{}{
		"result":           RemoteObject{Type: "string", Value: out.thrown},
		"exceptionDetails": d.buildExceptionDetails(out.thrown),
	}
}

func (d *RuntimeDomain) releaseObject(_ *Session, params json.RawMessage) (json.RawMessage, []Event, error) {
	var p struct {
		ObjectID string `json:"objectId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, nil, fmt.Errorf("invalid params: %w", err)
	}
	d.objects.Release(p.ObjectID)
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}
