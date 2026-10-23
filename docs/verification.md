# Implementation verification

Verified on 2026-10-23 using Go 1.24.1 on macOS arm64.

| Check | Result |
| --- | --- |
| `CGO_ENABLED=0 go test -v ./...` | Passed; all ordinary tests and table cases; optional native test run separately |
| `CGO_ENABLED=0 go vet ./...` | Passed |
| `go test -race ./...` | Passed |
| `CGO_ENABLED=0 go build ./cmd/aliceloop` | Passed |
| Cross-build: Windows amd64 | Passed |
| Cross-build: macOS arm64 and amd64 | Passed |
| Cross-build: Linux amd64 | Passed |
| `aliceloop selftest` | All 3 targets collected in 14/40 ticks, with 2 blocked moves, 2 jumps, differential heading, probability ranking, Bézier execution, and final completion telemetry |
| `aliceloop doctor` | Passed; ADB installed, no device attached; absent runtime and model configuration reported without failure |
| Runtime installation | Official MaaFramework v5.14.3 macOS aarch64 release downloaded, checksum verified, extracted, and loaded in an isolated verification directory |
| Native Maa integration | Replay controller captured the original 80×60 frame; a real Maa/PaddleOCR model recognized `123`; stop/destroy lifecycle passed twice in one process |
| Browser console | Loaded simulation, started run, streamed frames/probabilities/coordinates/logs, completed with zero remaining targets; run/stop and origin restrictions also covered by HTTP/WebSocket tests |
| Provider contracts | Jev JSON request/score parsing, timeout fallback, OpenAI logprobs/letter fallback, recipe compilation, and recovery validation tested with local HTTP servers |

The native ABI verification exposed an asynchronous Maa tasker shutdown hazard; the implementation now waits for stop completion before destroying its objects. OCR spike tests also verify that a confirmed position discontinuity requires a fresh heading probe. Browser verification found and fixed final-state publication and a status-refresh loop.

No physical Android device or Windows window was available. Native Windows behavior is cross-compiled, not hardware-tested. No paid/model-service requests were made. Real hardware, game-specific capture/input support, and configured model quality remain deployment checks. Sample game recipes require target-specific coordinates and controls.

Temporary release archives, OCR models, verification logs, cross-build outputs, and preview servers are removed after verification. The unmerged implementation remains in its managed worktree for review.
