# Offline experiments for Responses

These are synthetic consumer decisions. Only test code may use the
prototypes. No provider runs or authorized queue recordings are available.
Real prices, completion rates and retention are NOT_RUN. The examples
assume USD 0 external spend. The host controls each identifier and deletes
all fixtures when the test ends.

## Responses Batch

Evaluate four independent single-turn documents for one model, `fixture`.
The host owns input and output files, job ID `batch_fixture` and each
`custom_id`, scoped to account and endpoint. Use POST /v1/responses
JSONL, original per-document schema and a 4096-byte line limit.
A synthetic tariff charges 2 micro-USD per input token and 8 per
output token, including any metered failed work. Require at least 95%
successful documents by hour 24 inclusive, a total at most 1000
micro-USD and a real independent queue. Report job completion separately
from document success. No discount is assumed.

## Previously uploaded PDF

Compare the serialized input_file parts of two reads of one synthetic
PDF as URL, inline data and `file_id`. The host uploads, resolves
`file-fixture` against a trusted account, endpoint and PDF MIME, checks
access on every read and deletes it at or before a synthetic one-hour
expiry. No upload or fetch is allowed in this experiment. Require an
actual repeat reader, no extra upload charge and fewer body bytes than
inline data for both reads combined, with binding intact. URL fetch
costs are outside this measurement.

## Hosted execution

Inspect a synthetic container_file_citation event with container and
file IDs. The fixture owner retains access metadata for 20 minutes and
is responsible for deletion. No invocation or download, zero spend.
Require a real data owner, permitted retention, verified provenance
and a complete cost estimate within an approved budget before adding
execution. The web and file search allowlist remains in force.

## Demand inventory

Count only named consumers and explicit lifecycle requirements in the
prompty market and adoption studies of 2026-12-18. Each row requires a
named consumer, status transitions, remote cancellation semantics, a
retention agreement and a funded deadline before reconsideration.
No operations or stored resources are authorized now, with zero spend
and zero retention. IDs below describe questions for a future host,
who would own storage and deletion.

| Direction | Input and purpose | Prospective ID | Consumers | Status / cancel / persistence requirements | Adopt |
|---|---|---|---:|---|---|
| Video | prompt to video | job ID | 0 | 0 / 0 / 0 | No |
| Delegation | delegated task and result | task ID | 0 | 0 / 0 / 0 | No |
| A2A | inter-agent message and status | peer and task ID | 0 | 0 / 0 / 0 | No |

These counts concern remote operations in this evidence set only.
Local tool calls and an external framework's video example do not
identify a prompty consumer. No implementation is planned for these rows.

## Results

Run `make test MODULES=". adapter/openai"` and `make fuzz MODULES=.`
in this repository. The only new Go files for these trials are tests.

**Responses Batch — no.** TestOfflineQueue and TestOfflineQueuePreflight
use in-memory JSONL buffers and the actual Responses preparation and
parser from the phase tests. A completed job can contain a failed row.
Check ReconcileBatchResults before using individual rows. Missing,
unexpected and repeated IDs invalidate correlation even when one row
looks usable. Each document must also pass its own original schema.
The fixture supports a single ended job. It does not implement a queue
service or dispatch generation. The 4096-byte bound in FuzzAuditBatch
is an application record limit, independent of the public handle codec.

| Document | Hour | Input tokens | Output tokens | Micro-USD | Successful by 24 h |
|---|---:|---:|---:|---:|---|
| a | 1 | 80 | 10 | 240 | Yes |
| b | 24 | 100 | 10 | 280 | Yes |
| c | 25 | 90 | 20 | 340 | No, late |
| d | 2 | 10 | 0 | 20 | No, row error |

The synthetic queue spends 880 micro-USD and delivers 2/4 on time.
It misses the 95% criterion. No real queue was identified.

**PDF reference — no.** TestOfflinePDF calls responseInputMedia for
URL and bytes and projects the existing ID through the same SDK input
union in test code. Two serialized parts totaled 2,950 bytes inline,
140 via URL and 92 via ID. No upload path exists in the reference
trial. A changed host record fails without falling back to bytes.
No real repeat reader or measured effect on its traffic was identified.

**Hosted execution — no.** TestOfflineCitation admitted two search
kinds and rejected all four other kinds. Metadata was available one
second before expiry and unavailable at expiry or upon loss of rights.
There were zero code executions and downloads. No production owner,
storage approval, verified output provenance or full price is available.

**Lifecycle evidence for the three demand rows.**
TestResponseStreamHandleCloseIsLocalAndLazy closes a running reader
with the remote handle still in progress. TestOfflineRemoteCancel
observes zero requests on lazy Close and one explicit cancellation
POST returning `cancelled`. The handle records cancellation while
the output remains incomplete. Neither close nor an unconfirmed
cancel establishes a stopped billable job. No migration is needed.
