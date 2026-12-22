# Offline input and routing experiments

Protocol fixed before implementation. The consumer is a synthetic document
intake application. Its owner controls permission to send content, budget,
calibration and routing. No authorized provider recordings are available.
Use deterministic in-memory HTTP fixtures only. Never send documents.
Model names below identify fixtures, not tested service availability.
The provider version, invoice, latency and observed usage are **NOT_RUN**.

## CountInput

Use genai v1.85.0 (`gemini-2.5-flash`, inline image and text) and
anthropic-sdk-go/v2 v2.26.0 (`claude-sonnet-4-5-20250929`, inline PDF,
text and one function). Freeze the translated input during one checked
preparation. Require explicit permission and exact destination binding.
Reject oversized serialized bodies before transport, independently of
the token limit. Exercise the byte limit at size minus one, size and
size plus one. Count only, never generate or retry. Keep the local
estimator as the default.

For each adapter, use a 300-token inclusive budget. Three synthetic
usage labels are 299, 300 and 301. A fourth is unknown and is excluded
from error denominators. Measure mean absolute error, admission above
budget, rejection within budget, serialized request bytes, local p95
and extra cost. A count is still an estimate. Require fewer false
rejections and no extra false admissions.

## Decisions

Use openai-go/v4 v4.15.0 (`gpt-6-luna`, DecisionService) and genai
v1.85.0 (Gemini Decision 2 fixture, separate `v1beta` client).
Fixtures use text only. Compare six labeled documents, three requiring
review and three clear, against structured JSON checked by prompty.
A false admission passes a review case. A false rejection sends a clear
case to review. Count abstentions separately. Missing or invalid evidence
never authorizes a pass. Preserve provider scores and refusals separately.
A flag cannot replace RoleDriftJudge, which requires a reason.

The application compares a named review probability at 0.80 for OpenAI
and the Gemini noul value at 0.65. Include values immediately below, at
and above each boundary. Keep the named category and severity score for
inspection. No cross-model calibration is implied. Require fewer false
rejections, zero false admissions and zero missing results.

## Decision rule

Agreed synthetic consumer limits for each additional call are USD 0.001 and
250 ms p95. Exercise equality and over-limit cases independently.
Use nearest-rank p95 of measured fixture calls. Local HTTP incurs no
provider charge. Unknown production costs must stay unknown. The consumer supplies cost, latency and risk limits as
parameters. These values apply only to this synthetic evaluation.
Reject each deployment independently until provider observations
establish every criterion. Missing provider data here does not block
the library release.

## Reproducing the comparison

From the root checkout with the committed workspace and Go 1.27.5, run

```sh
GOWORK="$PWD/go.work" go test -mod=readonly -race -count=1 -v ./adapter/testdata/experiments
```

The fixtures live under `testdata` so a standalone core build does not
import any provider SDK. No network credentials are required. The input
media are synthetic byte markers, not decodable provider documents.
`counts.json` supplies synthetic local-estimate targets, count responses
and usage labels. `intake.json` supplies human-review labels and fixed
outputs. Latencies include local work only. With four or six observations
the nearest-rank p95 equals the maximum. These small samples exercise
the decision rules and cannot estimate production quality.

| Baseline | False admits | False rejects | Unknown | Mean absolute token error | Request body bytes | Local p95 |
|---|---:|---:|---:|---:|---:|---:|
| Gemini estimator | 1 | 1 | 1 | 4/3 | 0 | 1 µs |
| Anthropic estimator | 1 | 1 | 1 | 4/3 | 0 | 26.542 µs |
| Structured validator and application flag | 0 | 1 | 0 | n/a | 0 | 531.75 µs |

The structured validator checks the schema of an existing response.
A valid boolean may still be the wrong routing decision. All fixture calls cost USD 0 in provider charges.

### Presence checks before projection

OpenAI's scalar probability is zero both for a missing field and for an
explicit zero. The SDK field metadata distinguishes these inputs.
In genai v1.85.0 a repeated question ID with a final zero, a missing
`noul` field and an explicit zero can all produce the same typed map.
The decision test must check the original response for duplicate IDs
and required fields before using that map. See
`TestPresenceCounterexample` and `TestGeminiPresenceCounterexample`.

## Measurements and decisions

Run `make test-e2e` in the source checkout to include this consumer.
`TestE2EOfflineExperiments` uses the workspace only for its child test.
The tables report one race-enabled run on darwin/arm64. Body sizes are
totals delivered to the in-memory HTTP transport, excluding headers.
No bytes left the process. The count timer covers the explicit call
after preparation. The decision timer includes SDK request construction,
local response decoding and the application route. The structured timer
starts with a recorded output. These are distinct local costs.

| Replay | False admits | False rejects | Unknown usage or abstentions | Mean absolute token error | Request body bytes | Local p95 |
|---|---:|---:|---:|---:|---:|---:|
| Gemini count | 0 | 0 | 1 | 1/3 | 1,192 | 38.709 µs |
| Anthropic count | 0 | 0 | 1 | 1/3 | 2,140 | 88.333 µs |
| OpenAI decisions | 0 | 0 | 0 | n/a | 2,382 | 1.327 ms |
| Gemini decisions | 0 | 1 | 0 | n/a | 2,154 | 1.1605 ms |

**CountInput — no deployment.** The document intake owner saw fewer
false rejections on the three labeled inputs for each adapter. The
fourth input has no usage label. A test decorator copies only the
countable fields from the same translation checked by `adapter.Prepare`.
It freezes the JSON body and binds it to the checked profile. The
synthetic client submits just that body to a count endpoint in memory.
It covers neither general request options nor live SDK token accounting.
Keep local estimation and the independent byte guard. Provider usage,
incremental cost and p95 are NOT_RUN. No savings claim follows.

**Decisions — no deployment.** The document routing owner saw one
fewer false rejection with OpenAI and no improvement with Gemini.
The tag-free question is named by the application. OpenAI uses
`DecisionService.New`, Gemini uses a separate `Decisions.Create`
client with the synthetic model identifier `gemini-decision-2`.
OpenAI refusals retain the other answers but cannot issue a route.
Gemini uses a keyed answer map and does not supply the OpenAI
per-question refusal variant. The consumer preserves Gemini input blocks and their
reasons separately from question refusals. Neither permits a route.
The two-option fixtures require complete probabilities with a sum
within 0.000001 of one, confidence and matching level labels. The synthetic consumer requires exact
field names for the probability pairs. The choice must maximize
probability, its confidence must match that maximum and the two-level
score must equal the expected level. Gemini noul confidence is the
larger of the two outcome probabilities. Score confidence can depend
on the model and is checked only for presence and range. Malformed
responses are protocol errors. Cancellation before either call prevents
transmission. Count responses must be a single unambiguous JSON object.
Provider quality, cost and p95 are NOT_RUN. Keep structured validation.

Both decisions apply to the synthetic consumer only. The application
chooses its own `limits` (micro-USD, duration, allowed false admissions
and per-model threshold). `TestConsumerPolicy` exercises the boundaries
with hypothetical observations. No runtime branch or library default
is installed.
