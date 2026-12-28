package cdp

import (
	"encoding/json"
	"time"

	"github.com/dop251/goja"
	"github.com/nyasuto/uzura/internal/js"
)

// RuntimeDomain handles CDP Runtime domain methods.
type RuntimeDomain struct {
	*pageState
}

// Register adds Runtime domain handlers to the registry.
func (d *RuntimeDomain) Register(r HandlerRegistry) {
	r.HandleSession("Runtime.enable", d.enable)
	r.HandleSession("Runtime.evaluate", d.evaluate)
	r.HandleSession("Runtime.callFunctionOn", d.callFunctionOn)
	r.HandleSession("Runtime.releaseObject", d.releaseObject)
}

func (d *RuntimeDomain) enable(sess *Session, _ json.RawMessage) (json.RawMessage, []Event, error) {
	d.page.SetConsoleObserver(func(vm *js.VM, method string, args []goja.Value) {
		d.sendConsoleCall(sess, vm, method, args)
	})
	r, err := json.Marshal(struct{}{})
	return r, nil, err
}

func (d *RuntimeDomain) sendConsoleCall(sess *Session, vm *js.VM, method string, args []goja.Value) {
	remoteArgs := make([]RemoteObject, len(args))
	for i, arg := range args {
		remoteArgs[i] = d.objects.Reference(vm, arg)
	}
	_ = sess.SendEvent("Runtime.consoleAPICalled", map[string]interface{}{
		"type":               method,
		"args":               remoteArgs,
		"executionContextId": mainContextID,
		"timestamp":          float64(time.Now().UnixMilli()) / 1000.0,
	})
}

func (d *RuntimeDomain) buildExceptionDetails(errMsg string) map[string]interface{} {
	return map[string]interface{}{
		"exceptionId":  1,
		"text":         "Uncaught",
		"lineNumber":   0,
		"columnNumber": 0,
		"exception": RemoteObject{
			Type:        "object",
			Subtype:     "error",
			ClassName:   "Error",
			Description: errMsg,
		},
	}
}

func (d *RuntimeDomain) makeExceptionThrownEvent(details map[string]interface{}) *Event {
	ts := float64(time.Now().UnixMilli()) / 1000.0
	evtData, err := json.Marshal(map[string]interface{}{
		"timestamp":        ts,
		"exceptionDetails": details,
	})
	if err != nil {
		return nil
	}
	return &Event{Method: "Runtime.exceptionThrown", Params: evtData}
}
