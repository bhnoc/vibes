# ThousandEyes service health

## Goal

The inspector shows the health of one monitored service next to the traffic observed for that node.

## Objective

Serve a normalized measurement from a local file, then from a poller or an OpenTelemetry adapter that writes the same model. Cloud test groups are a separate view, defined in [THOUSANDEYES-GALAXIES.md](THOUSANDEYES-GALAXIES.md).

The first version adds a Service health card to the React Node Inspector in this checkout. The hosted event's Building, cinematic Inspector, and Insights boards are separate from this checkout.

## Data flow

A local JSON file supplies normalized samples for one monitored service and one vantage point per mapped node. The server loads it at startup with the optional service-health-file flag. The read-only endpoint serves the latest measurement and up to 30 trend points at or before the selected time. An absent sample and a sample older than the configured maximum age have distinct states. An explicit node identifier links each measurement to the observed network. Map only nodes that represent the agent's measurement context.

The first version uses an explicit Inspector replay timestamp. It is independent of the traffic replay cursor. The card is hidden during traffic archive playback. Further work can connect a shared cursor to Building and Insights once those boards are available. Keep test and agent identifiers stable across consumers.

For a real feed, use a server-side ThousandEyes poller or an OTLP Collector adapter that writes the same normalized model. Keep account credentials with the adapter. Verify actual test fields and timestamps before adding the adapter. The endpoint is disabled in public lockdown mode. Use a sanitized allowlist before providing service metadata on public boards.

## Try it in the lab

From backend, run the Go command with the fixture and the normal Vite frontend. Use a node ID from your lab in a local copy of the fixture and start the backend with that path.

    go run ./cmd -addr 127.0.0.1:8080 -service-health-file ../docs/examples/service-health.example.json

Open the node Inspector and select December 8, 2026 at 16:22 UTC for the example. Compare an earlier healthy interval, the degraded interval, and a time before any samples. The fixture node is named 192.168.1.10. Fixture data is explicitly labelled in the UI when configured as an example. Restart the backend after editing the file.

Engineering checks include Go tests for replay and empty or stale results, and the frontend test and build commands. The first real-network check is to compare observed traffic from one home VLAN with one mapped measurement series.
