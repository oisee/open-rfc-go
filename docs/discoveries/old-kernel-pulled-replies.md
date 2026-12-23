# Old kernels: pulled replies, logon echo, metadata gaps, single-byte refusals

Live, 2026-12-12, against two systems:

| System | SAP_BASIS | Kernel | Code page |
|---|---|---|---|
| "old" | 700 | 722 | 4103 |
| "new" | 750 | 753 | 4103 |

The client was this library at v0.2.0 plus the changes described here. Every
run went through `cmd/orfc-sniff`, so the capture sits next to each result.

**Provenance.** The facts below come from captures of this library's own
traffic, decoded with `cmd/orfc-viewer`, and from comparing call results with
what SAP GUI (SE16) shows for the same selection. We did not capture or
consult SAP SDK traffic to derive the fixes. Public descriptions of the APPC
header bits supplied the names for what the captures show: the `vector` bit
names (`F_V_SEND_DATA 0x04`, `F_V_RECEIVE 0x08`) from pysap and the Wireshark
SAP dissector, the `info4` streaming bit (0x02) from the saprfclib protocol
notes, and CPI-C return code 25 = `CM_PROGRAM_STATE_CHECK`. We took no code
from any of them.

## 1. Kernel 722 waits for the client to pull each fragment

A reply longer than 28,000 bytes of application data arrives as several APPC
records. Both kernels mark every non-final record the same way: `vector`
`F_V_RECEIVE` only (0x08 on the opening `F_SAP_SEND`, 0x00 on the `F_RECEIVE`
continuations), no end-of-message bit, header `timeout` -1. The final record
has `vector` 0x0c and `timeout` 500. The kernels differ in `info4`:

| | info3 | timeout | info4 | after a non-final fragment |
|---|---|---|---|---|
| kernel 722 | 0x03 | -1 | 0x00 | waits for the client |
| kernel 753 | 0x01 | -1 | 0x02 | sends the next fragment itself |

On 722 the client answers every non-final fragment with one empty `F_RECEIVE`.
It has the shape this library already sends to end a streamed request: info 1,
vector 0, no SAP parameters, and the async data-operation info with a
28,000-byte receive buffer at offset 2, communication index 0xffff and the
session's connection index. Each request makes the gateway send one more
fragment.

The gateway's reaction to other replies:

| Client reply to a 722 non-final fragment | Gateway |
|---|---|
| nothing (v0.2.0) | waits until the call times out |
| empty `F_SEND_DATA` | APPC rc 25 (`CM_PROGRAM_STATE_CHECK`), SAP rc 221 |
| `F_RECEIVE` with buffer size 0 | an empty 80-byte `F_RECEIVE`, then waits again |
| a second `F_RECEIVE` after that empty reply | APPC rc 25, SAP rc 221 |
| `F_RECEIVE`, buffer 28,000 at offset 2 | the next fragment |

On 753 the same `F_RECEIVE` is surplus. The gateway streams anyway, and after
the final fragment it answers the extra receive with an 80-byte record that
carries APPC rc 18 (deallocated normal). The conversation is gone, and the next
call on that connection fails with `CM_NO_DATA_RECEIVED`.

So the client pulls only when the streaming bit is clear
(`appc.IsPulledFragment`), and it decides once per reply, on the opening
fragment. A reply whose fragments disagree ends the call and closes the
session, because a wrong guess either deallocates the conversation or leaves
the call waiting. This rule rests on two kernels. It is an observation, not a
documented protocol guarantee; another kernel may behave differently.

One run each confirmed the behaviour. On 722 the client pulled replies of 2, 3
and 73 fragments (73 for 2,000 `RFC_READ_TABLE` rows of 1,024 bytes). On 753,
with the pull keyed on `info4`, one run carried 78 streamed fragments with no
client record between them. Before that change, one surplus `F_RECEIVE`
preceded each deallocation.

## 2. Kernel 722 sends the logon user echo unpadded

Tag 0x0150 (CHAR12) holds 12 bytes for a six-character user, where newer
kernels send all 24. The grammar now accepts 1 to 24 bytes.

## 3. RFC_GET_FUNCTION_INTERFACE on SAP_BASIS 700 returns PARAMS only

`RESUMABLE_EXCEPTIONS`, `REMOTE_BASXML_SUPPORTED`, `REMOTE_CALL` and
`UPDATE_TASK` are missing. The client requests them, but the function's
interface on that release does not declare them. A missing output now decodes
as "not reported": an empty `RemoteCall`, false flags, zero resumable
exceptions. `PARAMS` stays mandatory.

## 4. RFC_METADATA_GET can end the conversation

On SAP_BASIS 700, `RFC_METADATA_GET` (DEEP) for `SIW_RFC_READ_REPORT` ends in an
ABAP runtime error. The reply carries APPC rc 18 and the text
`MESSAGE_TYPE_UNKNOWN` (program `SAPLRFC_METADATA`). The server deallocates the
conversation before the client has sent the call itself. Since #9 such a
lookup fails the call with its own error instead of going on to encode on the
dead conversation.

The flat path cannot describe a table type whose line is a data element
(`SIW_TAB_CODE`, line `SIW_DTE_CODE`). For an exported parameter of that shape
the client now builds the type graph from `RFC_GET_STRUCTURE_DEFINITION` and
does not send `RFC_METADATA_GET`; on 753 the graph had also been dropped
because of a `LIKE` row. Both are described in
[like-field-parameter-metadata.md](like-field-parameter-metadata.md). Any other
shape still goes to `RFC_METADATA_GET`.

## 5. Kernel 753 refuses a logon in code page 1100

A wrong password produces the error-class reply. It states the code page as
`1100` and writes the message text (`0x0402`) one byte per character. Its
preamble also carries three controls the success grammar knows: `0x0161`
(1 byte) after the capabilities, `0x0020` (46 bytes) and `0x0021` (10 bytes)
after the client address. The success grammar carries the last two at 92 and
20 bytes.

The decoder now accepts those three controls, each once and at those widths,
only in a code page 1100 refusal and only before `ResponseStart`. It decodes
the texts as ISO 8859-1 and refuses control bytes. A refusal in any other
four-digit code page outside the UTF-16 family (`41xx`) fails closed, and so
does a UTF-16 refusal that carries the optional controls, because neither has
been observed. The caller now sees SAP's own message, "Name or password is
incorrect (repeat logon)", instead of "invalid preamble".

Another system adds a fourth control, `0x0450` (3 bytes), right after the code
page; its kernel release is not known. The success grammar carries it at 6
bytes. It is accepted under the same rules. Only the tags and lengths of that
reply were recorded, not its values.
