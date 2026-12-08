# PayMatch — UPI / QR Ph Reconciliation

PayMatch reconciles a shop's **UPI, GCash, Maya or QR Ph statement** against the sales the shop recorded. It tells you which digital sales were actually paid, and which payments **failed**, are **stuck pending**, were **reversed** or were **credited twice**. It also keeps the owner's **personal money** out of the shop's takings.

It is one Go binary with no dependencies outside the standard library. It serves a small web interface on `127.0.0.1` and stores everything in one local JSON file. It makes no network calls. Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)**: free, open-source tools for micro and small businesses in India and the Philippines.

Explainer: <https://sreenivas-sadhu-prabhakara.github.io/paymatch-upi-qr-ph-reconciliation/>

## What it does

Import the statement you downloaded from your bank, UPI merchant app or e-wallet. Then import the day's sales from a till or POS export, or type them in. The tool then:

1. **Works out which inflows settled.** Rows that share a reference (UTR, RRN, wallet reference) are read as one payment's history:
   - A pending row followed by a success row is one payment.
   - A `Reversed`/`Refunded` row, or a debit under the same reference and amount, takes the money back.
   - A second success under the same reference is a **duplicate settlement**. It is counted once and flagged.
   - `Failed`, `Pending` and unrecognised statuses never count as money received. A pending payment older than your follow-up days is flagged **overdue**.
2. **Pairs sales with settled payments.**
   - First by the reference the cashier noted. The last four or more digits are enough, and an amount mismatch is reported.
   - Then by equal amount, nearest in time, inside a match window (default 30 minutes). Pairing is greedy by smallest gap.
   - Sales with no time are paired within the same day.
3. **Names the unpaid sales.** If a sale's only lookalike payment failed or is pending, it is a **failed attempt**: ask the customer to pay again, or wait. A sale with nothing on the statement gets **no payment**. A screenshot at the counter is not a settled payment.
4. **Separates shop from personal money.** A settled inflow that pays for no sale is *personal* if one of these applies:
   - the payer is on your personal list (name, UPI ID, phone or account number);
   - its note contains one of your personal keywords;
   - you marked it personal by hand.

   Otherwise it is *unexplained* until you record the sale or mark it. If the same payer pays the same amount twice within minutes and there is only one sale, the extra payment is flagged as a **possible double payment**, which means a refund may be owed.

The output covers the whole period:

- headline totals: digital sales, paid and settled, not paid, unexplained, personal, failed/pending, reversed/duplicate, and cash sales for the drawer count;
- a per-day summary;
- a list of what to check, ordered by severity;
- a CSV export of every sale and payment with the tool's finding.

Statement import copes with real exports:

- the header row is found below a preamble;
- columns are recognised by name (Date, Txn Date, Amount, Credit/Debit, Deposit/Withdrawal, Dr/Cr, Type, Status, UTR, RRN, UPI Ref No, Reference No., Payer, VPA, Narration, Remarks, …) and the mapping is shown back to you;
- comma, semicolon and tab separators are all accepted;
- day-first or month-first dates, and 12- or 24-hour times;
- the UPI reference and payer are pulled out of bank narrations such as `UPI/CR/412345678901/RAMESH K/…`.

Re-importing an overlapping statement is safe. Rows already in the book are skipped, and a payment that has since settled is updated in place.

## Who it's for

Shops taking **UPI** in India, or **GCash, Maya or any QR Ph code** in the Philippines, alongside cash. That means kiranas, sari-sari stores, tea stalls, bakeries and pharmacies. It suits especially the shops whose QR code is the owner's own account, where family transfers, rent and salary land next to the day's sales.

## The named rules it works within

The tool connects to no payment system. It reads the statement your provider gives you. These are the instruments that make that statement the record, and they explain how the tool treats it:

| Rule | Instrument | What the tool does with it |
| --- | --- | --- |
| Payment systems in India are regulated by the RBI | Payment and Settlement Systems Act, 2007 | Treats the provider's statement as the record of what settled |
| UPI is operated by NPCI; transactions are P2P or P2M | NPCI UPI framework | Reads UPI references (UTR/RRN) as the payment's identity; does not decide whether your account is P2M |
| Time limits for reversing failed transactions and compensating customers | RBI circular *Harmonisation of Turn Around Time (TAT) and customer compensation for failed transactions using authorised Payment Systems*, 20 Sep 2019 | Flags pending payments past a **user-set** follow-up period. The limits are not hard-coded; check current rules |
| Payment systems in the Philippines are overseen by the BSP | National Payment Systems Act (Republic Act No. 11127) | Treats the bank or wallet statement as the record |
| E-money issuers (wallets) | BSP Circular No. 649 (2009), on electronic money | Reads wallet exports (status, reference, payer) the same way as bank statements |
| National QR code standard | QR Ph, adopted under BSP Circular No. 1055 (2019) | Treats a QR Ph receipt as an ordinary inflow on whichever account is behind the code |
| Merchant vs personal account use | Your bank's or wallet's own terms | Separates shop and personal inflows. It does **not** judge whether your account type is allowed for business |

## Install and run

```sh
# Go 1.25 or later
go build -o paymatch-upi-qr-ph-reconciliation .
./paymatch-upi-qr-ph-reconciliation            # http://127.0.0.1:8080/

# another port or data file
./paymatch-upi-qr-ph-reconciliation -addr 127.0.0.1:8137 -data ~/paymatch.json

# checks
gofmt -l . && go vet ./... && go test ./...
```

To try it, go to **Import** and choose *Load the India example* or *Load the Philippines example*. The example files are in [`web/examples/`](web/examples/), and the end-to-end test reconciles them. To remove an example afterwards, delete its day under **Settings**.

Layout:

- `main.go`: flags and server start-up.
- `server.go`: the stdlib `net/http` JSON API.
- `store.go`: the one JSON file, written atomically with mode 0600.
- `internal/paymatch/`: the pure logic. `money.go` holds exact amount parsing in minor units, `when.go` dates and times, `csv.go` statement and sales import, `book.go` the data model and idempotent merge, `reconcile.go` matching and classification, and `export.go` the CSV export.
- `web/`: the embedded interface.
- `docs/`: the Pages explainer.

## Scope and accuracy

What it does **not** do:

- **No split payments.** One sale paid in two transfers, or one transfer covering two sales, is not paired automatically. Record the sale with the reference, or mark the payment shop by hand.
- **No gateway settlement batches.** It does not reconcile a payment gateway's T+1 settlement reports against bank credits, or work out MDR, wallet fees or taxes.
- **Matching is exact on amount.** A rounding difference is not matched, except when the sale carries the payment's reference. Then the difference is reported.
- **Sales have no identity.** Importing the same sales file twice adds the sales twice. Statements are de-duplicated by reference (or by time, amount and payer when there is no reference).
- **Statements are taken at their word.** A row marked success can still be disputed or reversed later. Re-import the newer statement and the tool updates it.
- **Narration parsing is best-effort.** It covers the common slash and hyphen UPI layouts. If your bank's layout is missed, the reference and payer stay empty and pairing falls back to amount and time.
- **Ambiguous dates** such as `03/04/2026` are read by the date order you set: day-first by default for India, month-first for the Philippines.
- **Defaults are conventions, not rules.** The 30-minute match window and the 10-minute double-payment window are this tool's choices. The 1-day pending follow-up is a placeholder; set it from your provider's published turnaround time.
- **No legal opinion.** It does not tell you whether you need a merchant account, and nothing here is legal, tax or accounting advice.

Calls made while building, noted for the record:

- An empty status cell counts as success, because plain bank statements list only posted entries.
- "Deemed approved" counts as pending.
- A disputed payment counts as received but is flagged as at risk.
- Personal rules apply only to inflows that paid for no sale, so a family member who buys something is still the shop's sale.

## Licence

MIT. See [LICENSE](LICENSE).
