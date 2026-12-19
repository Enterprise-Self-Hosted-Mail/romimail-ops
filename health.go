package main

import "context"

var healthProbes = [...]string{"live", "ready", "primary"}

// Independent probes share the caller's deadline, so a slow readiness check
// doesn't delay starting the other checks. Only this goroutine writes the map.
func (a api) health(ctx context.Context) object {
	type probeResult struct {
		key   string
		value any
	}
	results := make(chan probeResult, len(healthProbes))
	for _, key := range healthProbes {
		go func() {
			path := "/healthz/" + key
			if key == "primary" {
				path = healthPath
			}
			data, err := a.get(ctx, path, nil, key != "primary")
			var value any = data
			if err != nil {
				value = object{"error": err.Error()}
			} else if key == "primary" {
				value = data["health"]
			}
			results <- probeResult{key, value}
		}()
	}
	result := object{}
	for range healthProbes {
		probe := <-results
		result[probe.key] = probe.value
	}
	return result
}
