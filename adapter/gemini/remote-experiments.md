# Offline Interactions experiment

Evaluate a synthetic background text turn and one follow-up with
`previous_interaction_id`. Exercise Create, Get and Cancel on an isolated
local transport. Store an opaque interaction ID with model, endpoint,
provider and host account in a RemoteResponseHandle. The synthetic
application owns authorization, retention and explicit deletion. Its
retention window is one hour, with no external spend or automatic
polling. A foreground reader can close locally without canceling work.
Only an observed canceled state confirms remote cancellation.

Require a named background consumer, explicit storage consent, proven
profile and account binding, a repeatable read after restart and an
approved cost and retention window. Until then keep GenerateContent.
Provider performance, pricing and retention are NOT_RUN.

## Result

**Interactions — no.** Run `make test MODULES=adapter/gemini`.
TestOfflineInteractions exercises the genai v1.85.0 client with
`gemini-2.5-pro` as a fixture identifier and a separate v1beta
transport. The fixture covers stored text only. It issues eight local
requests. Create returns `i1`. An initial Get and two reads from a new
client with a restored handle produce the same text. The host retains
its permission and expiry records across this simulated restart.
The next Create sends `previous_interaction_id` set to `i1` and
returns `i2`. A Cancel that still reports work in progress returns an
unknown outcome. A second explicit Cancel confirms cancellation.
Only DELETE removes the second record. Closed readers, expired and
deleted records, incompatible bindings, revoked permission and
background with storage disabled make no request.

The test proves the mapping for this transcript. No named consumer
with storage permission and production binding evidence was found.
Keep GenerateContent. No public API or migration is introduced.
