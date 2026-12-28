package cdp

import "encoding/json"

// registerStubs adds no-op handlers for CDP methods that Puppeteer and
// Playwright call during connection setup. Without these, the clients
// receive -32601 errors and may fail to initialize.
func registerStubs(s *Server) {
	empty := emptyHandler

	// Browser domain.
	s.Handle("Browser.getVersion", handleBrowserGetVersion(s))
	s.Handle("Browser.setDownloadBehavior", empty)

	// Page extras that Puppeteer expects.
	s.Handle("Page.setLifecycleEventsEnabled", empty)
	s.Handle("Page.setInterceptFileChooserDialog", empty)
	s.Handle("Page.getNavigationHistory", handleGetNavigationHistory)

	// Runtime extras.
	s.HandleSession("Runtime.runIfWaitingForDebugger", handleRunIfWaitingForDebugger)

	// Without a layout there is nothing to scroll.
	s.Handle("DOM.scrollIntoViewIfNeeded", empty)

	// Emulation stubs.
	s.Handle("Emulation.setDeviceMetricsOverride", empty)
	s.Handle("Emulation.setTouchEmulationEnabled", empty)
	s.Handle("Emulation.setFocusEmulationEnabled", empty)
	s.Handle("Emulation.setEmulatedMedia", empty)

	// Log and Performance stubs.
	s.Handle("Log.enable", empty)
	s.Handle("Performance.enable", empty)

	// Security stubs.
	s.Handle("Security.enable", empty)

	// Inspector stubs.
	s.Handle("Inspector.enable", empty)

	// Audits stubs (puppeteer-core >= 25 enables Audits during page init).
	s.Handle("Audits.enable", empty)
	s.Handle("Audits.disable", empty)

	// Network stubs (puppeteer-core >= 25 sends these during page init).
	// setUserAgentOverride is accepted but not applied; wiring it into the
	// fetcher is tracked separately.
	s.Handle("Network.setUserAgentOverride", empty)

	// There is no cache. Puppeteer turns it off to intercept requests.
	s.Handle("Network.setCacheDisabled", empty)

	// ServiceWorker stubs.
	s.Handle("ServiceWorker.enable", empty)

	// Fetch and CSS stubs.
	s.Handle("Fetch.enable", empty)
	s.Handle("Fetch.disable", empty)
	s.Handle("CSS.enable", empty)

	// Overlay stubs.
	s.Handle("Overlay.enable", empty)
}

func emptyHandler(_ json.RawMessage) (json.RawMessage, error) {
	return json.Marshal(struct{}{})
}

func handleBrowserGetVersion(s *Server) Handler {
	return func(_ json.RawMessage) (json.RawMessage, error) {
		return json.Marshal(map[string]interface{}{
			"protocolVersion": s.protocolVersion,
			"product":         s.browserVersion,
			"userAgent":       s.userAgent,
			"jsVersion":       "goja",
		})
	}
}

func handleGetBrowserContexts(_ json.RawMessage) (json.RawMessage, error) {
	return json.Marshal(map[string]interface{}{
		"browserContextIds": []string{},
	})
}

func handleRunIfWaitingForDebugger(_ *Session, _ json.RawMessage) (json.RawMessage, []Event, error) {
	r, err := json.Marshal(struct{}{})
	if err != nil {
		return nil, nil, err
	}

	return r, []Event{contextCreatedEvent(mainContextID, "", "")}, nil
}

func handleGetNavigationHistory(_ json.RawMessage) (json.RawMessage, error) {
	return json.Marshal(map[string]interface{}{
		"currentIndex": 0,
		"entries":      []interface{}{},
	})
}
