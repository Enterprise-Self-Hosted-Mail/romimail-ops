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
				if primary, ok := data["health"].(object); ok && len(primary) > 0 {
					value = primary
				} else {
					value = object{"error": "primary health data unavailable"}
				}
			}
			results <- probeResult{key, value}
		}()
	}
	result := object{}
	for range healthProbes {
		select {
		case probe := <-results:
			result[probe.key] = probe.value
		case <-ctx.Done():
			for _, key := range healthProbes {
				if _, ok := result[key]; !ok {
					result[key] = object{"error": ctx.Err().Error()}
				}
			}
			return result
		}
	}
	return result
}
