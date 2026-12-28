# Inbound Freight-Bill Audit & 3-Way Match (Rate-LR-POD)

A free, single-binary tool that audits a transporter's freight bill before you pay it. Every bill line is matched three ways: to the **lane rate you agreed**, to the **lorry receipt (LR)** it claims to bill, and to the **proof of delivery (POD)** for that LR. It flags rate variances, over-weight, over-distance, duplicate and missing LRs, and missing PODs. It checks the bill's GST against the transporter's declared position, and it draws up an **approved-for-payment statement** that lists the disputed lines.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/), open-source software for micro and small businesses. Runs on your own machine; nothing is sent anywhere.

## What it does

- **Rate contract**: per transporter and lane, charged per tonne (with an optional minimum chargeable weight), per km (for an agreed lane distance) or per trip, each valid for a date range. Overlapping rates for one lane are refused. A line is priced at the rate valid on its LR date.
- **LRs and PODs**: keyed one at a time or pasted in a block (tab-separated from a spreadsheet, or CSV). A block is all or nothing, and every bad row is named. Pasting an LR again replaces it, which is how a batch of POD dates is recorded.
- **Freight bills**: header (bill number, date, freight total, GST rate and amount) plus pasted lines: `LR no, from, to, billed kg, billed km, rate Rs, amount Rs`.
- **The audit**, per line:
  - **held** (nothing paid): the LR is not on record, belongs to another transporter, has no POD, shows a different lane, is a repeat billing of an LR already billed (ordered by bill date, so entry order does not change the answer), or no contract rate covers the lane on that date. Close contract lanes are named.
  - **short-paid** (paid at contract, excess disputed): billed amount above contract, weight above the LR weight (or the contract minimum), km above the lane distance, or rate above the contract rate.
  - **notes**: within your tolerance, billed below contract, the bill's own arithmetic, a look-alike LR number (differs only by zeros), a missing e-way bill number on a high-value LR.
- **The bill as a whole** is held when its lines do not add to its freight total, when its GST rate does not fit the transporter's position, when it shows 12% on or after 22 September 2025, or when its GST amount is off by more than your rounding tolerance.
- **Statement**: approved freight, disputed freight, GST on the approved freight, and the amount payable to the transporter. Under reverse charge it shows the GST you pay the government yourself. It is shown on screen and can be printed or downloaded as CSV. It is stamped **DRAFT** until you confirm your tolerances and e-way bill limit.
- **Corrections that rewrite history are shown first**: a rate or tolerance change, or a bill saved or removed, that would change the approved amount of any line already entered on another bill lists those lines and waits for you to confirm. This is how an older bill keyed late, repeating an LR already approved on a newer bill, is caught before it takes that approval.

## Who it's for

Manufacturers, distributors and traders in India who hire transporters and pay monthly freight bills, where the person approving the bill has no time to check every line against the contract, the LR and the POD.

## The named rules it implements

| Rule | How the tool uses it | Source (checked) |
| --- | --- | --- |
| GTA GST: 5% under reverse charge if the transporter has not opted in; 5% charged by the GTA without credit, or 18% with full credit, if it opted in by declaration; the 12% option ended on 22 September 2025 | Each transporter's position is recorded and copied onto every bill when saved; a bill whose rate does not fit is held; 12% on or after 22-09-2025 is held; bills dated before it are not rate-checked | [GST Council FAQ, Sept 2025](https://gstcouncil.gov.in/sites/default/files/2025-09/faq.pdf); [Notification 15/2025-CT(Rate)](https://accounts.iith.ac.in/pdf/GST/15-2025-CTR-eng1758171762.pdf) (Open MSME law check, 22 Dec 2026) |
| E-way bill needed when consignment value including tax is above Rs 50,000 (CGST Rule 138); States may set another intra-State limit | A setting (default Rs 50,000); an LR above it with no e-way bill number gets a note, never a change to the freight paid | [CBIC, CGST Rule 138](https://taxinformation.cbic.gov.in/content/html/tax_repository/gst/rules/cgst_rules/active/chapter16/rule138_v1.00.html); [taxmann](https://www.taxmann.com/post/blog/e-way-bill-rules) (law check, 22 Dec 2026) |
| E-way bill numbers grow from 12 to 14 digits from 1 January 2027 | Stored as text; length never validated | [taxgst.in](https://taxgst.in/e-way-bill-number-change-january-2027/) (one source only, law check 22 Dec 2026) |
| Time of supply under reverse charge, CGST Act section 13(3): the earlier of the payment date and the day after 60 days from the invoice | The reverse-charge note names the GST that falls due on disputed freight unless a credit note removes it | [CBIC, CGST Act s.13](https://taxinformation.cbic.gov.in/content/html/tax_repository/gst/acts/2017_CGST_act/active/chapter4/section13_v1.00.html) (read 29 Dec 2026) |
| Contractor TDS: section 393(1) Table Sl. No. 6(i), Income-tax Act 2025 (old section 194C), codes 1023/1024 | **Not computed.** The statement says it is before TDS and names the section | [section 393 text](https://www.aubsp.com/income-tax-act-2025-section-393) (law check, 22 Dec 2026) |

Rounding: amounts are integer paise; rate times weight is rounded half up to the paisa (`internal/freight/money.go`, `MulDivHalfUp`). Every statutory figure lives in `internal/freight/params.go`.

## Install and run

Go 1.25 or later, nothing outside the standard library.

```sh
go build -o inbound-freight-bill-audit-3-way .
./inbound-freight-bill-audit-3-way -addr 127.0.0.1:8080 -data ./inbound-freight-bill-audit-3-way-data.json
# open http://127.0.0.1:8080
go test ./...
```

The data file is created on first save, with permissions `0600`: only your user account (and an administrator of the machine) can read it. It holds transporter names, GSTINs, rates and bills. Writes are atomic (temp file then rename). An empty, cut-off or unreadable file is refused at start, with a message, instead of being opened as empty. Exported statement filenames carry only an internal number, never a transporter's name or GSTIN.

## Scope and accuracy

- It does **not** decide whether your input tax credit is allowed, compute TDS, read the e-way bill portal, file anything, or pay anyone.
- It audits only what you enter. A wrong contract rate or a mistyped LR weight gives a wrong answer; the tool cannot know.
- One bill line is one LR's freight. Detention, loading, unloading, toll and other charges are not audited (see the Detention & Demurrage Claim Capturer).
- The first billing of a repeated LR is approved, with a note naming the repeat; it cannot know which of two bills you already paid. If the repeat is the older bill and is keyed after the newer one, saving it first lists the newer bill's line it would hold.
- A transporter's GST position is one value at a time, copied onto each bill when it is saved. A position that changed between financial years must be set correctly before that year's bills are saved.
- Reverse-charge GST is shown on the approved freight. The note beside it gives the reverse charge on the disputed freight too: under CGST Act section 13(3) that also falls due on the day after 60 days from the bill date, paid or not, unless a credit note or revised bill removes it.
- Place names and LR numbers are matched ignoring case, spaces and punctuation, and an LR label ("LR", "LR No.") is ignored. Spelling variants such as "Poona" and "Pune" are not merged; the tool names close lanes instead.

Related Open MSME tools: [Digital Consignment Note (Bilty/LR)](https://sreenivas-sadhu-prabhakara.github.io/digital-consignment-note-bilty-lr/), [Dispute-Proof ePOD](https://sreenivas-sadhu-prabhakara.github.io/dispute-proof-epod-otp-photo/), [E-Way Bill Bulk Generator & Expiry Guard](https://sreenivas-sadhu-prabhakara.github.io/e-way-bill-bulk-generator-expiry/), [Freight E-Invoice IRN Maker (GTA)](https://sreenivas-sadhu-prabhakara.github.io/freight-e-invoice-irn-maker-gta/), [Detention & Demurrage Claim Capturer](https://sreenivas-sadhu-prabhakara.github.io/detention-demurrage-claim-capturer/).

MIT licence.
