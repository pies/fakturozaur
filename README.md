# Fakturozaur

A GNOME app (Go, GTK 4, libadwaita) that makes invoices and sends them to KSeF, the Polish e-invoice system. The interface is in Polish.

- **Invoices**: VAT in PLN, VAT-exempt, for clients abroad and in other currencies (VAT in PLN at the NBP rate), and corrections, also to invoices issued outside KSeF.
- **KSeF 2.0**: FA(3) invoices in an interactive session, login with a KSeF certificate or a token. The UPO (receipt) is kept.
- **PDF** with the QR code, in Polish, in English or in both.
- **Templates** that make a draft on demand or every month. Nothing is sent without a click.
- **Undo** (Ctrl+Z) for every change that isn't a sent invoice, until the app closes. In the editor it goes step by step.
- **Archive** under each list, for what is kept but not used any more. Templates rest there.
- **Products**: a line on an invoice is a product, found by typing a part of its name. One that is not there yet is added from the same place. The unit and the VAT rate come from the product; the price can be changed on the invoice.
- **Bank accounts**: a company can have several, also in one currency. An invoice gets the first one in its currency, or the one chosen on it.
- **Statistics**: sums, the biggest clients and what sells, for 12 months, a year or all years, moved back and forth with arrows, in any currency. Each month is drawn over the same months of every other year. Other currencies are converted at NBP's average rate of the day each invoice was issued (or the last one before, on a day without a table). With *Po inflacji*, amounts are in the prices of the latest month of Eurostat's index of consumer prices (HICP) of the currency's country; there is no recent one for GBP and USD. Rates and prices are kept in the database.
- **Several companies**, with shared clients and products. The first tab is named after the chosen company: its short name, or its name without the legal form.
- **Import from inFakt**: company data, bank accounts, number formats, clients, products, invoices and corrections with their original PDFs.

## Install

### Download

Get `fakturozaur-linux-x86_64.tar.gz` (or `aarch64` for ARM) from [Releases](https://github.com/pies/fakturozaur/releases): **latest** is built from every change, and a version such as v1.0.0 stays as it is. Then:

    tar xzf fakturozaur-linux-x86_64.tar.gz
    cd fakturozaur-linux-x86_64
    ./install.sh

The builds are made on Ubuntu 26.04, so they run on any Linux with GTK 4.21 and libadwaita 1.9 or later. Put the folder where it can stay first: the app runs from it.

### Build

    ./install.sh

Needs Go 1.27, a C compiler, GTK 4 and libadwaita. The first build compiles the GTK bindings and takes several minutes. Without the development packages, `build.sh` gets their headers into `.sysroot`.

### macOS

Not tried on a Mac yet. With [Homebrew](https://brew.sh):

    macos/setup.sh                        # Go, GTK 4 and libadwaita
    ./build.sh -o faktury . && ./faktury  # to run it from here
    macos/package.sh                      # macos/out/Fakturozaur.app with GTK inside, and a zip

The app needs the version of macOS that it was built on, or a newer one, and the same kind of processor. `macos/send.sh user@host` copies the source to another Mac.

## Where things are

- `~/.local/share/faktury/faktury.db` (on a Mac `~/Library/Application Support/Fakturozaur/faktury.db`): everything, including the XML that was sent. **Back this file up.**
- The app was called Faktury at first. Its ID (`local.pies.Faktury`), program file and Linux data folder keep that name, so that data and keyring entries are still found.
- Certificates, keys and tokens are in the system keyring, not in the database.

## How sending works

A draft, a client, a product or a company changes only when saved; leaving with changes asks about them (a template saves by itself). While a form is open, a copy of what is typed is kept apart in the settings table, and the next start opens the form again with it after a crash. The sale date is picked from three months, this one in the middle. A draft has no number or date. It gets both when it is sent, because KSeF treats an invoice with an earlier date as an offline one. The invoice is written down as *being sent* before anything goes out. If the connection breaks, the app closes the session and looks for the invoice by its hash, so it is never issued twice. When KSeF refuses an invoice, it becomes a draft again and its number is free.

Not supported: offline modes, advance and final invoices, margin schemes, OSS, attachments, receiving cost invoices.

## Test

    go test ./internal/...
    KSEF_LIVE=1 go test ./internal/ksef -run Live -v   # sends invented invoices to KSeF's test environment
    PDF_OUT=/some/dir go test ./internal/pdf           # keeps the PDFs to look at
    NBP_LIVE=1 go test ./internal/nbp                  # asks NBP for rates
    PRICES_LIVE=1 go test ./internal/prices            # asks Eurostat for prices

`TestScreens` in `internal/ui` clicks through the app and takes pictures; it needs a display of its own (see the test). The FA(3) schema in `internal/invoice/testdata` comes from [CIRFMF/ksef-docs](https://github.com/CIRFMF/ksef-docs).

## License

MIT, see `LICENSE`. Other software it uses is listed in `THIRD_PARTY.md`.
