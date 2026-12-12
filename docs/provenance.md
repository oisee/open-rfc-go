# Provenance

Every file in this repository that was ported from
[`open-rfc`](https://github.com/marianfoo/open-rfc) is listed here with the
exact upstream file and commit it came from, and what changed in translation.

This table exists for two reasons. Apache License 2.0 §4(b) requires prominent
notices stating which files were changed. And it is the index used to propagate
an upstream fix: when open-rfc changes `src/protocol/ni.ts`, this table says
which Go file to look at, and the recorded commit says how far behind we are.

Upstream baseline: `847036dce5e29015bbc266a4d19cc9c15295a831` (open-rfc 0.2.3).

### Where the rest of the code came from

The table above is the ported half, recorded here as Apache-2.0 §4(b) requires.

Everything **not** in it — the fast serialization codec, the server side, xRFC
and the recursive metadata graph, callbacks, pinned sessions, the debugger and
the ADT tunnel — was developed here **clean-room**: from our own wire captures
against our own systems, recorded with the sniffer in `cmd/orfc-lab` and decoded
with `cmd/orfc-viewer`, without reference to SAP's SDK or its documentation. Each
finding is written up in `docs/discoveries/` and is traceable to the capture it
came from.

No SAP library is linked, none is needed to build or run this, and no SAP
licence was taken.

To check whether a ported file has drifted, with an open-rfc checkout alongside
this one:

```sh
git -C ../open-rfc log --oneline 847036d..origin/main -- src/protocol/ni.ts
```

## Ported source

| open-rfc file | open-rfc commit | open-rfc-go file | Modifications |
|---|---|---|---|
| `src/protocol/ni.ts` | `847036d` | `internal/ni/frame.go` | Rewritten in Go. `Buffer` → `[]byte`; thrown `RangeError`/`Error` → returned wrapped sentinel errors; `#private` fields → unexported fields; the `bytes.ts` typed-array intrinsic guards are dropped as inapplicable (see below). |
| `test/ni.test.ts` | `847036d` | `internal/ni/frame_test.go` | Rewritten for `testing`. One upstream case has no Go analogue (see below); three Go-specific cases added for slice aliasing and a fuzz target. |
| `test/protocol-property.test.ts` (NI cases only) | `847036d` | `internal/ni/property_test.go` | Rewritten for `testing`. Upstream's hand-rolled `DeterministicRandom` → `math/rand/v2` PCG with a fixed seed, so the sequences differ while the invariant asserted is the same. |
| `src/protocol/bytes.ts` | `847036d` | `internal/wire/wire.go` | Rewritten in Go. Only `CheckedByteReader`/`CheckedByteWriter` are ported (as `wire.Reader`/`wire.Writer`); the intrinsic typed-array geometry helpers are dropped — see the row in *Not ported, deliberately*. Thrown `RangeError`s → wrapped sentinel errors; the `Number.isSafeInteger` guards on written values → Go's fixed-width parameter types. |
| `test/bytes.test.ts` | `847036d` | `internal/wire/wire_test.go` | Rewritten for `testing`. The "reject overflow" assertion (`writeUInt8(256)`) has no Go analogue — the argument is rejected at compile time — so only its bounds-past-end half survives. One Go-specific case added (`TestReaderCopiesCallerData`). The intrinsic-geometry cases are not applicable (see below). |
| `src/protocol/rfcpro.ts` | `847036d` | `internal/rfcpro/rfcpro.go` | Rewritten in Go. Thrown `RangeError`s → wrapped sentinel errors; the `tag` argument is a `uint16`, enforcing its `0..65535` range by type; the optional decode-options object → an explicit `DecodeFieldHeaderLimited` variant, because `0` is a meaningful `maxValueLength` and cannot double as "unset". |
| `test/rfcpro.test.ts` | `847036d` | `internal/rfcpro/rfcpro_test.go` | Rewritten for `testing`. The invalid-`tag` cases and the `NaN`/non-integer `maxValueLength` cases have no Go analogue (type-enforced). `FuzzDecodeFieldHeader` added per the decoder-fuzzing rule. |
| `src/protocol/gateway.ts` | `847036d` | `internal/gateway/gateway.go` | Rewritten in Go. Thrown errors → wrapped sentinels; `node:net` `isIPv4` → `net.ParseIP` with explicit rejection of colon forms (refusing IPv4-mapped IPv6, as upstream does); the `GatewayAcceptInfo` enum → typed `uint8` flag constants. |
| `test/gateway.test.ts` | `847036d` | `internal/gateway/gateway_test.go` | Rewritten for `testing`. `FuzzDecodeNormalClient` added; it asserts semantic stability, not byte-identity, because service NUL/space padding and codePage permissiveness make decode non-injective (documented at the target). |
| `src/protocol/appc.ts` | `847036d` | `internal/appc/{appc,records,fragmentation,conversation}.go` | Rewritten in Go across four files. Thrown errors → wrapped sentinels (`ErrRange`/`ErrProtocol`/`ErrUnsupported`/`ErrState`); the `AppcPeerReturnCodeError` and `AppcNormalDeallocationWithoutDataError` classes → a `*PeerReturnCodeError` value and the `ErrNormalDeallocationWithoutData` sentinel; the `intrinsicUint8ArrayByteLength`/`snapshotUint8Array` geometry intrinsics → `len()` and slice copies (attack class absent in Go); optional record-header fields (TS `?`) → pointer fields, keeping unset distinct from an explicit zero; enums → typed `uint8` constants; the outgoing-planner's F_RECEIVE terminator slice is clamped explicitly, since Go slicing panics where `Buffer.subarray` clamps. |
| `test/appc.test.ts` | `847036d` | `internal/appc/appc_test.go` | Rewritten for `testing`. All 30 cases ported. The `ObservedContinuation` subarray-interception assertion is reduced to asserting the error (Go slices cannot be intercepted; the limit check still precedes the copy in code). |
| `test/appc-outgoing-fragmentation.test.ts` | `847036d` | `internal/appc/fragmentation_test.go` | Rewritten for `testing`. Cases with no Go analogue are dropped: "planner reads each caller accessor once" (no getters), the geometry-override half of the intrinsic-geometry test (a plain oversized/streamed bounds test is kept), the `Object.isFrozen` assertions, and the `1 as boolean`/non-integer/out-of-uint-range argument cases (type-enforced). |
| — | — | `internal/appc/fuzz_test.go` | Original work: `FuzzDecodeHeader`, `FuzzConversationDecoderPush`, and `FuzzDecodeSynchronousSendAcknowledgement`, per the decoder-fuzzing rule. No upstream counterpart. |
| `src/protocol/password-scramble.ts` | `847036d` | `internal/scramble/scramble.go` | Rewritten in Go. Thrown TypeError/RangeError → wrapped sentinels; the optional random seed → `ScrambleRfcPasswordRandomSeed` (a uint32 cannot double as "unset"); the per-position term is computed in int64 and masked, reproducing JS `& 0xff` on a seed-driven negative; the cleartext `fill(0)` scrub is dropped (Go cannot guarantee a []byte is not GC-copied). |
| `test/password-scramble-equivalence.test.ts` | `847036d` | `internal/scramble/scramble_test.go` | Rewritten for `testing`. The frozen SHA-256 over the full 21,592-vector sweep is reproduced exactly. |
| `src/protocol/rfc-error-envelope.ts` | `847036d` | `internal/rfcerr/rfcerr.go` | Rewritten in Go. `RfcErrorEnvelopeProtocolError` → a returned `*ProtocolError` carrying the same reason code; the `RfcErrorTag` enum → typed `uint16` constants; sets → `map[uint16]bool`; optional options → pointer fields; per-field JS type guards (non-object, non-Uint8Array, out-of-uint16 tag) dropped as unrepresentable in Go. |
| `test/rfc-error-envelope.test.ts` | `847036d` | `internal/rfcerr/rfcerr_test.go` | Rewritten for `testing`. The `{tag:-1}` INVALID_FIELD case and the `Object.isFrozen`/`Object.hasOwn` assertions have no Go analogue; `FuzzDecode` added. |
| `src/protocol/cpic.ts` | `847036d` | `internal/cpic/{cpic,logon,grammar,function}.go` | Rewritten in Go across four files. The Symbol-keyed projector functions + WeakSet/WeakMap error-metadata machinery → two typed errors, `*StructureError` (Rule, Fields) and `*ParseError` (Stage), read via `StructureRuleOf`/`ParseStageOf`; thrown errors → wrapped sentinels; the `CpicTag` enum → typed `uint16` constants; the bounded initial-logon RFCPING grammar (exact vs. `maxByteLength` coordinates) ported coordinate-for-coordinate; `intrinsicUint8ArrayView` → a slice; password/cleartext `fill(0)` scrubs dropped. |
| `test/cpic.test.ts` | `847036d` | `internal/cpic/{cpic_basic,cpic_composite,cpic_response}_test.go` | Rewritten for `testing`; all 42 cases ported. No-Go-analogue cases dropped: `{tag:-1}`, non-integer limit options, the Proxy-based CUT-preflight and geometry-override framing tests, `scramble(null)`, the reverse enum-name lookup, and `Object.isFrozen`/`"value" in field` assertions. Framing/trailer "before copying" behaviour is kept as a plain error assertion. |
| `test/cpic-initial-logon-grammar.test.ts` | `847036d` | `internal/cpic/grammar_test.go` | Rewritten for `testing`. The `number|null` builder options became explicit fields plus omit-flags; the rule is read via `StructureRuleOf`. |
| — | — | `internal/cpic/fuzz_test.go` | Original work: `FuzzDecodeFieldChain`, `FuzzDecodeInitialLogonResponse`, `FuzzDecodeFunctionResultFields`. No upstream counterpart. |
| `src/values/packed-decimal.ts` | `847036d` | `internal/value/packed_decimal.go` | Rewritten in Go. The `PackedDecimalInput` union → a decimal-string argument (Go callers format their own value); thrown errors → wrapped sentinels; intrinsic-geometry snapshot → len()/copy. |
| — | — | `internal/value/packed_decimal_test.go` | Original conformance vectors + round-trip/fuzz; upstream has no dedicated packed-decimal test (exercised via xRFC). |
| `src/values/unicode-scalar.ts` | `847036d` | `internal/value/unicode_scalar.go` | Rewritten in Go. Isolated-surrogate rejection became UTF-8 validity checking (Go strings cannot hold surrogates); thrown errors → wrapped sentinels; the character-reference value is taken from the number not the digit count (recurring-bug-class fix), preserved verbatim. |
| — | — | `internal/value/unicode_scalar_test.go` | Original tests + fuzz; upstream has no dedicated unicode-scalar test. Pins zero-padding transparency of XML entity references. |
| `src/values/decimal-float.ts` | `847036d` | `internal/value/decimal_float.go` | Rewritten in Go. bigint → math/big.Int; the input union → a string argument; thrown errors → wrapped sentinels; intrinsic-geometry snapshot → len()/copy. DPD (Cowlishaw) mapping and little-endian layout preserved. |
| `test/decimal-float.test.ts` | `847036d` | `internal/value/decimal_float_test.go` | Rewritten for `testing`. Exact DECF16/DECF34 hex vectors and the exhaustive 1000-encode / 1024-decode declet sweeps (with independent Boolean-equation oracle) reproduced. JS-only cases (decimal-object counting, geometry override, null/number/bigint input types) dropped or expressed as string inputs. |
| `src/values/classic-temporal.ts` | `847036d` | `internal/value/classic_temporal.go` | Rewritten in Go. bigint raw values fit int64, so int64 is used throughout; thrown errors → wrapped sentinels; intrinsic-geometry snapshot → len()/copy. Proleptic Gregorian calendar with the 1582-10-05..14 gap and the hybrid week-53 table preserved exactly. |
| `test/classic-temporal.test.ts` | `847036d` | `internal/value/classic_temporal_test.go` | Rewritten for `testing`. Exact little-endian vectors, per-EXID min/max boundaries, and the 1582 calendar-gap cases reproduced. JS-only cases (number-as-string, coercible objects, geometry override) dropped. |
| `src/metadata/recursive-metadata.ts` | `847036d` | `internal/metadata/recursive.go` | Rewritten in Go. Input is typed row structs (wire strings), so the hostile-JS-object hardening (proxy/accessor/prototype/symbol-key rejection) and `ImmutableMetadataMap` collapse; the semantic validation (allowed/required fields, text/integer/flag, row/node/edge/depth/property/byte budgets) and the graph algorithm (type grouping, offset/length geometry, Kosaraju SCC cycle detection, topological depth) are preserved. The many `reject()` sites use panic(*RecursiveMetadataError) recovered at Normalize's boundary. |
| `test/recursive-metadata.test.ts` | `847036d` | `internal/metadata/recursive_test.go` | Rewritten for `testing` with typed input. All 17 cases ported except the getter/proxy/sparse-array and top-level UNKNOWN/ACCESSOR/MISSING cases (no Go analogue); the hostile-text INVALID_TEXT case is kept. `FuzzNormalize` added (asserts no non-RME panic escapes). |
| `src/metadata/recursive-parameter-index.ts` | `847036d` | `internal/metadata/parameter_index.go` | Rewritten in Go. The WeakMap graph-branding and proxy/accessor/length-descriptor hardening collapse — a `*ParameterIndex` owns its state; the `(graph, index)` pair becomes methods; `cacheable` is always true. Thrown errors → wrapped `ErrParameterIndex`. |
| — | — | `internal/metadata/parameter_index_test.go` | Original unit tests (upstream exercises it via recursive-xRFC): validation, one-shot duplicate rejection, lookup, caching, work counters. |
| `src/protocol/classic-rfc.ts` | `847036d` | `internal/classicrfc/classicrfc.go` | Rewritten in Go. Thrown errors → wrapped sentinels; intrinsic-geometry helpers → slices/copies; the borrow-vs-snapshot ownership split kept as a boolean. `DecodeFunintRow` bounds the row below by the 402-byte stable prefix and ignores appended fields (recurring-bug-class fix). |
| — | — | `internal/classicrfc/classicrfc_test.go` | Original conformance tests (upstream has no isolated classic-rfc test): CHAR round-trip, table header, FUNINT ≥402 prefix + appended-field tolerance + short-row refusal, grouped result (scalars/tables flat+compressed/xRFC), rejection cases, owned-vs-copied ownership, and a fuzz target. |
| `src/metadata/rfc-function-interface.ts` | `847036d` | `internal/metadata/function_interface.go` | Rewritten in Go. Thrown errors → wrapped sentinels; PARAMS row width bounded below by 402 (recurring-bug-class fix). |
| `src/metadata/rfc-structure-definition.ts` | `847036d` | `internal/metadata/structure_definition.go` | Rewritten in Go. Thrown errors → wrapped sentinels; FIELDS row width bounded below by 138 (recurring-bug-class fix). |
| — | — | `internal/metadata/interface_definition_test.go` | Original conformance tests for both bootstrap decoders (upstream exercises them via rfc-metadata-get): result decode, narrow-row refusal, geometry validation, request builders. |
| — | — | `internal/rfctypes/rfctypes.go` | Shared `RfcStructureField`/`RfcStructureDefinition` types, extracted to a leaf package so `internal/metadata` and `internal/structure` avoid an import cycle (mirrors the upstream interfaces). |
| `src/values/classic-structure.ts` | `847036d` | `internal/structure/structure.go` | Rewritten in Go. Structure I/O is `map[string]any` (typed Go values); the int8Mode/bcd node-rfc representation options are dropped (INT8→int64, BCD/DECF→decimal strings); the WeakSet definition cache and intrinsic-geometry helpers collapse; thrown errors → wrapped `ErrStructure`. STRING/XSTRING (g/y) refused by the fixed codec, as upstream. |
| — | — | `internal/structure/structure_test.go` | Original conformance tests (upstream exercises it via classic-xRFC): per-type round-trip (C/N/I/s/b/X/P/D/8/F/temporal), initial values, geometry/dynamic-field/unknown-field rejection, and a fuzz target. |
| `src/values/classic-xrfc.ts` | `847036d` | `internal/xrfc/classic_xrfc.go` | Rewritten in Go. Flat structure/table xRFC XML codec for layouts carrying a STRING/XSTRING field. Rows are `map[string]any`; the int8Mode/bcd node-rfc representation options are dropped (INT8→int64, packed→decimal strings), so `ClassicXrfcOptions` collapses to `Limits`. The `ExactClassicXrfcParser` walks the decoded UTF-8 by a single byte offset (valid UTF-8 + ASCII tags make the separate char/byte cursors of the original unnecessary). Thrown errors → wrapped `ErrRange`/`ErrType`/`ErrProtocol`. CHAR/NUM capacity is measured in UTF-16 code units to match the original. |
| — | — | `internal/xrfc/classic_xrfc_test.go` | Oracle table tests reproduced from `test/classic-xrfc.test.ts`: escaping/base64 encode vectors, Unicode/empty-row byte-length pins, extended-scalar round-trips, blank date/time, float lexical accept/reject, numeric-entity decode, the malformed-input and limit-bound cases, and a fuzz target for the decoder. INT8/packed fixtures adapted to int64/decimal-string (identical wire bytes). |
| `src/values/recursive-xrfc.ts` | `847036d` | `internal/xrfc/recursive_xrfc.go`, `internal/xrfc/recursive_xrfc_codec.go` | Rewritten in Go over the already-validated `internal/metadata` graph. Recursive structure/table xRFC XML for arbitrarily nested types, resolving a function parameter to a root type node and walking the graph. The int8Mode/bcd modes are dropped (INT8→int64, packed/decimal-float→decimal strings). Dropped as inapplicable to Go: the WeakMap plan binding, the cross-invocation classification/validation caches, and the JS proxy/prototype/getter/symbol hardening (rows are plain Go maps/slices; the graph is our own `metadata.Normalize` output). Kept because they are correctness, not JS defensiveness: the depth-aware subtree-height check, cyclic rejection, node-identity-vs-map-key checks, and every size budget (depth/nodes/rows/cells/cell-bytes/parameter-bytes). Tag names use the reversible `EscapeTag` grammar. |
| — | — | `internal/xrfc/recursive_xrfc_test.go` | Oracle tests reproduced from `test/recursive-xrfc.test.ts`: full nested structure+table round trip, omitted-field initials, anonymous scalar-line tables with namespace tag escaping, blank temporal canonicalization, cyclic rejection at resolve, depth-limit enforcement, flat-fixed-not-required classification, and a decoder fuzz target. |
| `src/values/recursive-classic-xrfc.ts` | `847036d` | `internal/xrfc/recursive_classic_xrfc.go` | Rewritten in Go over the `internal/metadata` graph, reusing this package's classic-xrfc primitives. Resolves a parameter to a frozen descriptor tree (scalar I/C/g/y, structure, structured-line table) then encodes/decodes recursively; same classic-xrfc wire form (simple XML names, only `&`/`<`/`>` escaped, control chars rejected). Dropped as inapplicable: the descriptor subtree caches, the WeakSet plan-trust guard, and the JS proxy/prototype/getter/symbol hardening. The two-pass decode collapses to one (Go returns nil on error, so no partial output leaks). Cyclic rejection, depth/node/row/byte budgets kept. |
| — | — | `internal/xrfc/recursive_classic_xrfc_test.go` | Oracle tests reproduced from `test/recursive-classic-xrfc.test.ts`: the full four-way nested round trip (struct-in-struct, struct-in-table, table-in-struct, table-in-table) with the exact EXPECTED_XML, initial values, resolve errors (identity/cyclic/unsupported-scalar/depth/node), encode limits, decode malformed-input (prolog, doctype, attribute, `]]>`, surrogate, duplicate, reorder, base64, trailing, BOM, row limit), and a decoder fuzz target. |
| `src/pool/connection-pool-runtime.ts` | `847036d` | `internal/pool/pool.go` | **Redesign, not a port** (milestone 6). A generic `Pool[T]` with a `Factory[T]` (New/Validate/Close), bounded size, health validation on acquire, idle eviction, and graceful shutdown. The upstream ~2100-line Promise/scheduler/monitor runtime collapses to a FIFO waiter queue that hands a freed resource or slot directly to the next waiter (no lost wakeups), guarded by a mutex and `context.Context`. |
| — | — | `internal/pool/pool_test.go` | Reuse, MaxSize blocking + unblock-on-release, stale-validation discard, discard frees a slot, idempotent release, idle eviction, close-closes-idle, New-error slot return, context-cancel exhaustion, and a 64-goroutine concurrency stress under `-race`. |
| `src/transport/saprouter-route.ts` | `847036d` | `internal/saprouter/saprouter.go` | Rewritten in Go (milestone 6). Admits `/H/host[/S/service][/W/password]...` route strings, encodes the NI_ROUTE request payload (0x18 header + NUL-separated fields), and decodes the NI_PONG / NI_RTERR response. The WeakMap password side table becomes an unexported field and the toJSON/inspect redaction becomes a `String()` that emits only the redacted route; a default-service hop serialises an empty wire field. |
| — | — | `internal/saprouter/saprouter_test.go` | Oracle tests reproduced from `test/saprouter-route.test.ts`, including the exact NI_ROUTE payload hex, the 3-hop admit (byteLength 102, default-service empty wire field), completeRoute (byteLength 62), the NI_RTERR return-code −94 vectors (documented and modern trailer), the route rejection matrix, and two fuzz targets. |
| `src/transport/connectivity-socks5-tunnel.ts` | `847036d` | `internal/socks5/socks5.go` | **Redesign, not a port** (milestone 6). A `Dialer` that tunnels a target through a SOCKS5 proxy (RFC 1928): no-auth, username/password (RFC 1929), and SAP BTP Connectivity's method 0x80 JWT (locationId base64-encoded on the wire). The upstream ~950-line event/timer/DI runtime collapses to a blocking handshake over a `net.Conn` with context deadlines; the CONNECT reply is read exactly so tunneled data that arrives with it is preserved. |
| — | — | `internal/socks5/socks5_test.go` | In-process SOCKS5 server tests under `-race`: no-auth tunnel + echo, username/password, SAP JWT (base64 locationId verified), CONNECT rejection code, no-acceptable-methods, IPv4/IPv6/domain address types, trailing-bytes-after-reply preservation, and context deadline. |
| `src/lifecycle/session-context-runtime.ts` | `847036d` | `internal/lifecycle/lifecycle.go` | **Redesign, not a port** (milestone 6). `Managed` serializes all operations on one RFC session with a mutex (one call in flight, matching the physical connection), exposes an RFC_PING health probe, and `NewPool` wires a session into `internal/pool` as a health-checked, recyclable resource (New=open+logon, Validate=Ping, Close=Close). The upstream promise-queue + async keep-alive/reset state machine collapses to mutex + context.Context. Transaction units and explicit server-context reset remain separate wire work. |
| — | — | `internal/lifecycle/lifecycle_test.go` | Under `-race`: 50-goroutine serialization proof (max one in-flight call), RFC_PING health probe and error propagation, idempotent Close with post-close ErrClosed, and pool integration (reuse pings the session, discard closes it). |
| `src/transport/saprouter-ni.ts` (partial) | `847036d` | `internal/saprouter/saprouter.go` (`PerformRoute`) | The NI_ROUTE handshake over an established connection: send the route request as one NI record, read the NI_PONG acknowledgement or NI_RTERR error. |
| — | — | `internal/transport/transport.go` (`DialWith`, `ContextDialer`) | Milestone-6 routed/proxied dial: connect the first hop directly or through a SOCKS5 (`ContextDialer`) proxy, optionally perform the SAProuter NI_ROUTE handshake, then adopt the tunneled connection. Composes proxy + router. |
| — | — | `internal/saprouter/saprouter_test.go`, `internal/transport/dial_test.go` | NI_ROUTE handshake accept/reject over net.Pipe; DialWith router (via a listener acting as router+gateway), proxy (via a stub dialer), and proxy+router composition, under `-race`. |
| — | — | `rfc/*.go` (public API) | **Milestone 7, new public surface.** `rfc.Open(Destination)` → pooled, authenticated `*Client`; `Client.Call(fn, Params)` resolves the interface + structure layouts (cached), encodes native Go values, computes requested outputs, and decodes a typed `Result` (scalars/structures/tables). ABAP failures surface as a typed `*ABAPException` (errors.As); the taxonomy is `ErrClosed`/`ErrNotAuthenticated`/`ErrLogonRejected`/`ErrProtocol`/`ErrTransport`/`ErrUnknownParameter`. Routes/proxies via `Destination.Router`/`SOCKS5`. `client.CallResult` now carries the decoded `rfcerr.Envelope`; `lifecycle.Managed` gained a serialized `CallRaw`. Verified live against A4H (STFC_CONNECTION, STFC_STRUCTURE, and a typed FU_NOT_FOUND exception). Offline marshaller tests cover scalar round-trips, structure/table imports, and requested-output derivation. |
| — | — | `internal/sniffer/sniffer.go`, `cmd/rfc-sniffer` | **Original work (milestone 8 kickoff).** A framing-aware RFC proxy/sniffer: sits between an RFC client and a real SAP gateway, forwards the raw byte stream verbatim in both directions, and hands each complete NI record to an observer with a best-effort classification (GW_NORMAL_CLIENT, NI_ROUTE/NI_PONG/NI_RTERR, xRFC XML preview, else length+hex). Purpose: learn the wire for the RFC-server track (capture GW_REGISTER), capture real deep-xRFC (STFC_DEEP_*) traffic, and validate decoders against live bidirectional traffic. The sniffer now runs inside `cmd/orfc-lab` (ports 3200/3300, `-dump`); the former standalone `cmd/rfc-sniffer` was folded in. |
| — | — | `internal/sniffer/sniffer_test.go` | Under `-race`: verbatim forwarding both directions through an in-process proxy, and classification of an xRFC-XML client frame and an NI_PONG server reply. |
| — | — | `internal/sniffer/recorder.go`, `cmd/rfc-sniffer` (`-dump`) | `JSONLRecorder` captures every observed frame to a file as JSONL (direction, index, note, length, hex); the CLI `-dump`/`-dump-max` flags enable it with a sensitivity warning. Intended for recording real SAP-to-SAP RFC (e.g. system i5 → i3 through the proxy) to validate decoders and capture trusted-RFC / deep-xRFC / handshake wire. Captures are gitignored (`*.jsonl`). |
| — | — | `cmd/orfc-viewer` | Un-tangles an rfc-sniffer JSONL capture with the project's own decoders: the gateway record (version/requestType/address/service), APPC record functions, and reassembled CPIC/CUT requests and responses (function, parameters, tables, outcome/exception). Text or annotated `-json` output; values redacted unless `-values`. Validated on live SAP-to-SAP traffic — decoded real RFC_PING / RFC_SYSTEM_INFO calls and surfaced three findings (gateway requestType 4, an APPC 0x03 data-record variant, a CUT-response trailer mismatch worth investigating). |
| — | — | `cmd/orfc-viewer/inspector.html` (embedded), `examples/zopen_rfc_traffic_gen.abap` | A self-contained HTML inspector (embedded in `orfc-viewer`; served with `-serve` or written with `-html`) that renders a decoded transcript as a client↔SAP sequence diagram (gateway / APPC / CPIC CALL FUNCTION frames, expandable, redacted); loads a `.json` file or pasted JSON, no network. The ABAP report drives varied classic-RFC traffic (RFC_PING, RFC_SYSTEM_INFO, STFC_CONNECTION, STFC_STRUCTURE, RFC_READ_TABLE, STFC_STRING) from a calling system through the proxy for capture. |
| — | — | `internal/rfcserver/request.go` | **Original work (RFC-server track).** The server side of the CUT protocol: `DecodeCutFunctionRequest` decodes an inbound CALL FUNCTION (function name, kernel, requested outputs, import parameters, tables, xRFC parameters) — the mirror of `cpic.EncodeCutFunctionRequest` and the input half of dispatching to a Go handler. Reuses `cpic.DecodeFieldChainPrefix`. |
| — | — | `internal/rfcserver/request_test.go` | Round-trips against the client encoder (function/imports/tables/requested-outputs), an empty RFC_PING request, bad-prefix rejection, and a fuzz target. |
| — | — | `internal/rfcserver/response.go` | The server-side response encoder: builds a successful CUT response (the zero 0x0420 success control, export scalars, tables) that a client's `cpic.DecodeFunctionResultFields` reads as a success. Mirror of the client's response decoder. |
| — | — | `internal/rfcserver/response_test.go` | The client's decoder reads a server-built success response; and a full offline CUT round-trip — client encodes a request, the server decodes and echoes it, the client decodes the response — the protocol-level in-process peer. |
| — | — | `internal/rfcserver/dispatcher.go` | The RFC-server dispatch core: a `Dispatcher` binds a decoded request to a registered `Handler` (`Handle(fn, func)`), and `Dispatch(reqBytes) → respBytes` decodes, invokes, and encodes — returning a declared-exception response for an unknown function (`FU_NOT_FOUND`), a handler `*Exception` (its key), or a `SYSTEM_FAILURE` for any other handler error. Also `EncodeCutFunctionExceptionResponse`. The same core serves the in-process peer, a registered server, and the polyglot bridge. |
| — | — | `internal/rfcserver/dispatcher_test.go` | Under `-race`: echo dispatch read back by the client as success; unknown function → FU_NOT_FOUND; handler `*Exception` → its key; handler error → SYSTEM_FAILURE; malformed request → connection-level error. |
| `src/metadata/ddif-fieldinfo.ts` | `847036d` | `internal/metadata/ddif.go` | Rewritten in Go. Thrown errors → wrapped `ErrDdif`; intrinsic-geometry helpers → slices; DFIES row bounded below by its 1074-byte stable prefix with appended fields ignored (recurring-bug-class fix); validates via `structure.ValidateCodec`. |
| — | — | `internal/metadata/ddif_test.go` | Original conformance test (upstream has none isolated): DDIF result decode, DFIES/X030L cross-checks, DTEL/L/component-type/count rejections, request builder. |
| `src/metadata/rfc-metadata-get.ts` | `847036d` | `internal/metadata/metadata_get.go` | Rewritten in Go. Decoded output is `map[string]any` with `[]map[string]any` tables; hostile-JS-object hardening → map access; `ImmutableMap` → native map; thrown errors → wrapped `ErrMetadataGet`. The hardcoded `RFC_METADATA_GET(_TIMESTAMP)` bootstrap interfaces and structures are preserved verbatim; C/N/D/T INTLENGTH is halved to a character width as upstream. |
| `test/rfc-metadata-get.test.ts` | `847036d` | `internal/metadata/metadata_get_test.go` | Rewritten for `testing` over map[string]any outputs. Bootstrap shape, invocation builders, and function/structure/recursive/timestamp normalizers (including C-length halving and fail-closed timestamp outcomes) are covered. |
| `src/transport/ni-socket.ts` | `847036d` | `internal/transport/transport.go` | Go-idiomatic redesign, not a mechanical port. The event-driven JS stream plumbing (pause/resume backpressure, coalesced-byte adoption, timer schedulers, bounded frame queue) collapses to a blocking net.Conn with deadlines plus the streaming ni.FrameDecoder; context bounds reads. SAProuter/SOCKS5 routed adoption is milestone 6. |
| — | — | `internal/transport/transport_test.go` | Original tests over net.Pipe: round-trip, split-frame reassembly, closed-connection, context cancellation, oversize-length rejection. |
| `src/client/direct-cpic-session.ts` | `847036d` | `internal/client/session.go` | Go-idiomatic redesign, not a mechanical port. The Promise/AbortSignal orchestration collapses to a blocking `Transport` interface + `context`; the RfcFailure taxonomy → wrapped `ErrSession`. Implements the flat-call path: gateway GW_NORMAL_CLIENT, APPC Initialize/SetPartnerLuName/Allocate, CPIC initial logon wrapped in an APPC data message, and compact CUT request/response exchange (including STFC_CONNECTION). Streaming/pool/SAProuter are milestone 6. |
| — | — | `internal/client/session_mock_test.go`, `live_test.go` | Original tests: an offline end-to-end wiring test over a scripted mock transport (handshake + logon-success reassembly) and a network smoke test (skipped unless OPEN_RFC_LIVE=1) that logs on and calls STFC_CONNECTION against a real system. |

## Copied documentation

| open-rfc file | open-rfc commit | open-rfc-go file | Modifications |
|---|---|---|---|
| `docs/recurring-bug-class.md` | `847036d` | `docs/recurring-bug-class.md` | Verbatim prose, with an attribution header prepended and four relative links to `src/`/`test/` repointed at the upstream repository at that commit, since those paths do not exist here. |
| `docs/architecture.md` | `847036d` | `docs/architecture.md` | Adapted: layer table rewritten for Go packages, Node-specific ladder steps replaced, evidence hierarchy kept unchanged. |
| `DCO.md` | `847036d` | `DCO.md` | Verbatim (the document forbids modification). |
| `LICENSE` | `847036d` | `LICENSE` | Verbatim Apache License 2.0. |

## Not ported, deliberately

| Upstream | Why |
|---|---|
| `src/compat/**` | Exists to be bug-compatible with the archived `node-rfc` npm package and with `@sap/cds-rfc`. Neither has a Go consumer. |
| `src/compat/node-rfc-public-surface.ts`, `src/client/rfc-errors.ts` | The only upstream files containing third-party (SAP SE, `node-rfc`) code. Because they are not ported, this repository carries no `THIRD_PARTY_NOTICES.md`; if either is ever ported, that file and its Apache-2.0 attribution to SAP SE must come with it. |
| `src/protocol/bytes.ts` intrinsic helpers (`intrinsicUint8ArrayByteLength`, `intrinsicUint8ArrayView`, `snapshotUint8Array`) | Defend against JavaScript callers that override `Uint8Array` geometry accessors. Go slices expose no user-overridable geometry, so the entire class of attack is absent. The *intent* — never alias caller memory — is preserved by copying in `wire.NewReader`, `wire.Writer.Finish`, and the NI layer's `EncodeFrame`/`Push`. (The file's `CheckedByte*` classes *are* ported; see the ported table.) |
| `test/ni.test.ts`, case "encodes from intrinsic typed-array geometry" | Tests the above. No Go analogue is possible; `internal/ni/frame_test.go` covers the underlying intent with `TestEncodeFrameDoesNotAliasCallerPayload`. |
| `src/values/rfc-value-snapshot.ts` (+ `test/rfc-value-snapshot.test.ts`) | The value-layer twin of the `bytes.ts` geometry defense: it deep-copies a caller-supplied JavaScript value tree while rejecting proxies, getter traps, and cycles and enforcing node/byte/array budgets. Go callers pass typed values (structs, maps, slices), not proxy-trapped objects with accessors, so the entire attack class is absent. The *intent* — never retain or alias caller-owned memory, and bound sizes — is preserved by the encoders copying at their boundaries and by the existing wire limits. |
| `src/values/classic-bcd.ts` (+ `test/classic-bcd.test.ts`) | A node-rfc output-representation selector (`"string"` / `"number"` / a caller converter function) plus its error wrapper. Go has no node-rfc consumer: decoded BCD and decimal-float values are returned as precision-preserving decimal strings (see `packed_decimal.go`, `decimal_float.go`), and a caller converts to float64 or a decimal type itself. The mode/converter facade has no Go analogue. |
| `src/values/classic-int8.ts` | A representation selector converting the exact INT8 wire integer to/from `number` / `bigint` / `string` for a node-rfc caller. Go represents INT8 as its native `int64`, whose range is the type, so the mode machinery and the safe-integer/canonical-string guards collapse into the type. The 8-byte little-endian read/write itself lives in the structure codec (milestone tail, behind M4). |
| `src/metadata/immutable-map.ts` (+ its `isImmutableMetadataMap` trust predicate) | A wrapper that hides a `Map` behind private state because `Object.freeze(new Map())` stays mutable through `Map.prototype.set()`, plus a trust predicate for the (dropped) `rfc-value-snapshot` walk. Go gives immutability by keeping a native `map` in an unexported struct field with no exported mutators, so the wrapper has no Go analogue; metadata snapshots hold their entries in plain Go maps. |
| `test/modern-recursive-metadata.test.ts` | Tests `src/compat/modern-metadata.ts` (`toModernRfcMetadataFromRecursiveGraph`), the node-rfc-shaped projection of the recursive graph. `src/compat/**` is out of scope (no Go consumer), so this test has no Go analogue; the recursive-metadata core is covered by `test/recursive-metadata.test.ts`. |

## Deliberate divergences from upstream

A bug fix that upstream does not (yet) have. Each row is a wire fact observed
on a live system, not a preference; report it upstream and drop the row when
the fix lands there.

| open-rfc-go file | Divergence | Evidence |
|---|---|---|
| `internal/xrfc/classic_xrfc.go` (`unwrapBase64`, used by `DecodeBase64` and by `recursiveBase64Decode` in `internal/xrfc/recursive_xrfc_codec.go`) | Upstream validates an XSTRING cell's base64 verbatim: `length % 4 == 0`, the strict alphabet regex, and a re-encode round trip. The ABAP xRFC serializer emits base64 **MIME line-wrapped at 76 columns with a bare LF**, so every XSTRING longer than 57 bytes is rejected as "non-canonical base64". We strip CR/LF (only CR/LF) before the checks; the alphabet, length, padding and round-trip checks then run unchanged on the joined text, so embedded spaces, a non-standard alphabet and non-zero padding bits stay rejected. | A4H, SAP_BASIS 758/kernel 793: `SADT_REST_RFC_ENDPOINT` returned `RESPONSE.MESSAGE_BODY` as 404,172 bytes of base64 in 5,249 lines of exactly 76 characters (299,191 bytes decoded). Regression tests: `TestDecodeBase64LineWrapped`, `TestRCDecodeLineWrappedBase64`. |
| `internal/cpic/grammar.go` (`initialRichPreambleGrammar`), `internal/cpic/function.go` (`skipKernel916Lead`) | Upstream's initial RFCPING grammar has no coordinate for `0x0454` or `0x0527`, and a function response must start with `05000000`. An ABAP kernel 9.16 sends `0x0454` (36 bytes) after `0x0451` and `0x0527` (4 bytes) before `ResponseStart` in the RFCPING answer, and starts every function response with one `0x0527` field (`0527 0004 <4 bytes> 0527`). Both coordinates are optional with pinned widths. Only that exact lead is skipped; any other lead stays a protocol error. | Two systems on kernel 9.16 (SAP_BASIS 757 and 758): every logon failed with "initial CPIC RFCPING composite response does not match the bounded composite shape", and with the grammar fixed every call failed with "CPIC function response prefix is invalid". Kernel 7.54 answers carry neither field. Regression tests: `TestAdmitsKernel916RichComposite`, `TestDecodesKernel916FunctionResponseLead`. |
| `internal/appc/fragmentation.go` (`IsPulledFragment`, `IsNonFinalDataFragment`, `EncodeReceiveRequest`, `Info4Streaming`), `internal/client/session.go` (`pullNextFragment`) | Upstream only waits for reply fragments. Kernel 722 sends one fragment of a long reply and waits for the client; the client now answers each non-final fragment that carries timeout -1 and a clear `info4` streaming bit with one empty `F_RECEIVE` (the streamed-request terminator's shape). It decides once per reply and refuses a reply whose fragments disagree. Kernel 753 sets the streaming bit and gets no `F_RECEIVE`. | SAP_BASIS 700/kernel 722 and SAP_BASIS 750/kernel 753, [discoveries/old-kernel-pulled-replies.md](discoveries/old-kernel-pulled-replies.md) §1. Tests: `TestIsPulledFragment`, `TestEncodeReceiveRequestMatchesObservedPull`, `TestSessionPullsFragmentsFromOldGateway`, `TestSessionDoesNotPullStreamedFragments`, `TestSessionRefusesFragmentsThatDisagreeOnFlowControl`. |
| `internal/cpic/grammar.go` (`boundedTo`) | Upstream pins the logon user echo 0x0150 at exactly 24 bytes; kernel 722 sends it unpadded, so it is bounded at 1..24. | Kernel 722, discovery §2. Test: `TestGrammarAdmitsUnpaddedUserEcho`. |
| `internal/metadata/function_interface.go` (`optionalScalar`) | Upstream requires `RESUMABLE_EXCEPTIONS` and the three flag scalars; SAP_BASIS 700 does not return them. Their absence decodes as "not reported"; `PARAMS` stays mandatory. `requiredScalar` had no caller left and is removed. | SAP_BASIS 700, discovery §3. Test: `TestDecodeFunctionInterfaceBasis700Shape`. |
| `internal/cpic/logon.go` (`matchErrorPreamble`, `errorReplyCodePage`), `internal/rfcerr/rfcerr.go` (`SingleByteText`) | Upstream decodes a refused logon only with the exact twelve-tag preamble and UTF-16 texts. Kernel 753 refuses in code page 1100 with three optional controls in the preamble and single-byte texts; those are admitted at their observed widths, other single-byte code pages fail closed. `preambleMatches` had no caller left and is removed. | Kernel 753, discovery §5. Tests: `TestGrammarErrorRejectionWithOptionalControlsSingleByte`, `TestGrammarErrorRejectionSingleByteFailsClosed`, `TestGrammarErrorPreambleRejectsMalformedControls`. |

## Rules for adding to this table

- A ported file carries an SPDX header naming its upstream file and commit.
- A file with no upstream counterpart carries an SPDX header and no provenance
  line; it is original work.
- Record the commit you actually read, not `main`.

## OSG static authentication compatibility

`internal/rfcserver/adt_auth.go` adapts `decodeRfcLogon` from
`tools/protocols/rfc.mjs` and `authenticateLogon` from
`tools/protocols/rfc-server.mjs` in `oisee/open-steamgate` at exact commit
`13a3c5292eddb240d0c65b15a37a8788661410a4` (MIT there; ported by its copyright holder and
contributed here under Apache-2.0). It reuses the bounded Go CPIC chain decoder
and compares re-scrambled expected password bytes with the supplied field rather
than retaining a cleartext decoded password. The configured logon byte budget
(default 64 KiB) is an admission limit, not a protocol length claim.

`pkg/adtbridge/adtbridge.go` adapts the same server's startup validation into
`Check`/`Serve` and separate RFC options. Server hooks in `dispatcher.go` and
`serve_conscious.go` gate calls and bound static logon reassembly; the existing
HTTP origin, redirect, and header confinement code is unchanged.

`pkg/adtbridge/adtbridge_test.go` mirrors the static wrong-password, accepted
logon, incomplete-configuration, and cookie/CSRF forwarding assertions in
`test/protocol-rfc.mjs` at the same commit. Go-specific malformed input,
configured bounds, identity ownership, and a decoder fuzz target supplement
those assertions. JS socket rejection is a close with a server-side
`RFC authentication failed` log, not an in-band RFC exception. Demo behavior
remains the existing Go behavior. The subsequent operational-limits port below adds OSG's cross-connection
lock adoption and backend logoff on disconnect.


## OSG RFC bridge operational limits

Read-only reference: `oisee/open-steamgate` main at exact commit
`7d8e0617a8e5ded4ead65da534acf1f1b2021863`. The source is MIT there;
these adaptations are ported by its copyright holder (oisee) and contributed
here under Apache-2.0. `tools/protocols/server.mjs` calls
`createRfcAdtServer` without overriding `timeoutMs` or `maxConnections`; it
adds no separate RFC idle timeout or identity forwarding rule.

| OSG source | Go file | Translation |
|---|---|---|
| `tools/protocols/rfc-server.mjs`: `createRfcAdtServer`, `socket.setTimeout`, `server.maxConnections`, logon `conversationAuth` | `pkg/adtbridge/adtbridge.go` | Default 120 s HTTP request and socket inactivity timeout; default 64 live sockets per listener; configurable via Options. Excess sockets close immediately. A bounded read pump observes EOF/activity during HTTP work. Demo mode without backend credentials uses caller username and empty password; static/configured backend identity stays authoritative. Listener-local session registry; standalone ServeConn is isolated. |
| Same default options | `cmd/adt-rfc-bridge/main.go` | Existing timeout flag now also describes socket inactivity; new maximum-connections flag. Demo banner describes caller-name forwarding. |
| `tools/protocols/rfc.mjs`: `decodeRfcLogon`; `rfc-server.mjs`: demo `authenticateLogon` | `internal/rfcserver/adt_auth.go` | Reuses the existing bounded parser for demo identity; unlike static auth, demo does not require or verify password fields. Returned strings own their storage. Existing 64 KiB configured Go admission budget remains. |
| `tools/protocols/rfc-server.mjs`: `editingHandles`, `forgetSession`, session request chain, `endBackendSession` | `internal/rfcserver/adt_sessions.go` | Mutex/wait-group serialization replaces Promise chains. A known handle adopts the owner's cookies/CSRF only for the same authenticated (static) client/user identity; demo identities are claims, so demo sessions are never adopted (a deliberate divergence from OSG); successful LOCK records exactly 40 hex characters, successful UNLOCK/explicit logoff forgets handles, disconnect marks closed and forgets immediately. Pending own/borrowed requests finish before cookie-bearing logoff; GET uses min(request timeout, 5 s), manual redirects, no retry. Tracks observed cookie pairs for logoff, including ADT-path cookies. |
| `tools/protocols/rfc-server.mjs`: request context selection, `forwardAdt` | `internal/rfcserver/adt_handler.go` | Session-aware handler selects and serializes the shared context before HTTP work; successful responses update handle bookkeeping. Default stateful header with caller's explicit value preserved. Existing generic handler remains available. |
| `tools/protocols/rfc-server.mjs`: `fetchCsrfToken` | `internal/rfcserver/adt_csrf.go` | Adds JS's stateful header to the existing HEAD/GET token probe. |
| `test/protocol-rfc.mjs`, `test/adt-rfc-context.mjs` | `pkg/adtbridge/adtbridge_test.go`, `pkg/adtbridge/limits_test.go`, `internal/rfcserver/adt_sessions_test.go` | Forwarding fixture accepts disconnect logoff. Synthetic HTTP backend tests port caller attribution/spoof rejection, same-identity pooled SAVE, foreign client/user isolation, unknown/stale handles, UNLOCK/explicit logoff removal, owner disconnect, pending LOCK and borrowed SAVE cleanup. Go-specific tests cover default/configured limits, slot reuse, idle timer resets, backend cancellation, logoff deadlines/no retry/no-cookie behavior, cookie/CSRF serialization and rotation, handle/identity byte ownership, malformed demo logons, and `FuzzDemoLogon`. |

The OSG editing-context tests' ABAP runtime, repository creation/TMP tree,
nodepath, activation, source persistence, ETag and object-lock rejection
assertions have no bridge-only Go analogue: those are HTTP backend behaviors.
The Go tests use a synthetic backend to verify the bridge's session/identity
routing and cleanup without embedding OSG's ABAP runtime.

Existing Go origin/subtree confinement remains stricter than JS's origin-only
check, including for bridge-owned logoff. A configured subtree excluding
`/sap/public/bc/icf/logoff` prevents that request; backend idle expiry is the
fallback. Normal Go cookie-jar path/domain/expiry semantics and the existing
HTTP timeout covering response bodies remain; the new logoff sends the same
observed cookie pairs as JS. This port does not change unrelated body/frame
limits, metadata handlers, or wire response encodings.

## OSG RFC bridge shutdown

`pkg/adtbridge/adtbridge.go` adapts socket tracking and `closeProtocols` from
`tools/protocols/server.mjs` at exact OSG commit
`2fb365933d89b903d3f8f42286778894cbd47d73` (MIT there; ported by its
copyright holder under Apache-2.0). `Options.ShutdownGrace` defaults to the
JS five-second grace period. Cancellation and listener errors stop accepting,
wait for draining, close surviving sockets, and join connection handlers and
read pumps. In-flight backend work retains its configured request timeout;
subsequent cookie-bearing logoff retains its independent min(timeout, 5 s)
deadline. Serve therefore also waits for that bounded cleanup after grace.

`pkg/adtbridge/shutdown_test.go` ports the held-socket shutdown assertion in
`test/protocol-rfc.mjs` at that commit to RFC, adding cancellation/listener-error
coverage, blocked-logoff barriers, a bridge worker counter, in-flight completion
and early drain. The JS combined DIAG/RFC startup assertions are outside this
RFC-only library; no decoder or caller byte ownership changes are involved.
