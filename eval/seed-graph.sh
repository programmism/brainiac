#!/usr/bin/env bash
# Seed the curated graph for eval/corpus into a disposable evaluation database.
set -euo pipefail

cli="${1:?pass the path to the Brainiac CLI binary}"

remember() { "$cli" remember "$1" --summary "$2"; }
link() { "$cli" link --from "$1" --type "$2" --to "$3" --why "$4" --source "markdown://$5.md"; }

remember OrderService "The checkout backend persists orders for durability and publishes events for downstream consumers."
remember Postgres "The relational store persists orders so they survive a checkout process crash."
remember Kafka "The event stream carries OrderPlaced events to fulfillment and analytics."
link OrderService writes_to Postgres "Durable storage protects in-flight purchases when checkout crashes." orders
link OrderService publishes_to Kafka "Fulfillment and analytics consume OrderPlaced events after persistence." orders

remember "Payment Gateway" "The gateway can return transient failures or permanent declines when processing payments."
remember "Exponential Retries" "Transient payment failures are retried with exponential backoff and a three-attempt cap."
link "Exponential Retries" retries "Payment Gateway" "Transient gateway failures can recover on a later attempt." payments

remember "Search Index" "Search serves an eventually consistent copy of the primary write data."
remember "Event-Driven Sync" "Asynchronous replication updates search without coupling write latency to index availability."
link "Search Index" uses "Event-Driven Sync" "Checkout writes can complete during an index disruption." sync

remember "Identity Service" "The identity service issues service-to-service credentials."
remember "Short-Lived Bearer Tokens" "Services authenticate with automatically rotated tokens that expire after fifteen minutes."
link "Identity Service" issues "Short-Lived Bearer Tokens" "Leaked long-lived keys are hard to revoke." auth

remember Catalog "The catalog serves product pages from a cache backed by the database."
remember "Read-Through Cache" "A miss loads and caches the database value for sixty seconds; writes invalidate the key."
link Catalog uses "Read-Through Cache" "Database reads on a miss populate the product page cache." cache

remember "Chunk Tiering" "Rarely retrieved chunks move out of the hot vector index and can be promoted on demand."
remember "Cold Tier" "The cold tier holds infrequently retrieved chunks outside the in-memory vector index."
link "Chunk Tiering" demotes_to "Cold Tier" "Demotion keeps the in-memory index proportional to the working set." tiering

remember "Receiver calibration Fern-314" "Switch the receiver to its internal reference before recording gain."
"$cli" remember "Spare antenna ledger" --alias "warehouse record Pine-314 revision" \
  --summary "The spare antenna is stored in the tall cabinet."
remember "Receiver inspection Fern-3140" "Inspect the housing seal for cracks before attaching the receiver."

# A shape the edge budget cannot hold, so the eval can see how it is divided
# (the rest of this graph has far fewer relationships than the budget, so every
# bundle it produces fits whole and tells a trimmed answer from a thin one
# apart). Three entities whose fan-out is large enough that ANY TWO of them
# already exceed the budget: whichever is ranked last used to be shown none of
# its relationships. Deliberately off the corpus's domain so the existing
# queries and negatives are unaffected.
remember "Survey rig" "The rig carries the sampling head across a marked grid and logs a reading at each marker."
remember "Survey log" "The log records which markers were read, in what order, and by which rig pass."
remember "Survey crate" "The crate holds the physical samples lifted at a marker until they reach the bench."
for i in $(seq -w 1 30); do
  link "Survey rig" samples "Survey marker $i" "The rig takes a reading at every marker on the grid." orders
  if [ "$i" -le 25 ]; then
    link "Survey log" records "Survey marker $i" "The log keeps the reading order so a repeat pass can be compared." orders
  fi
  if [ "$i" -le 20 ]; then
    link "Survey crate" stores "Survey marker $i" "Samples lifted at a marker travel in the crate until the bench logs them." orders
  fi
done
