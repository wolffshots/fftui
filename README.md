# fftui

A terminal UI (Go + Bubble Tea) for browsing forex arbitrage **cycles** and
comparing their annualised returns against a savings account.

![fftui walking through the bundled demo dataset](demo.gif)

## Install

### Homebrew (macOS / Linux)

```sh
brew install wolffshots/tap/fftui
```

Builds from source (Go is installed as a build-only dependency) via
[wolffshots/homebrew-tap](https://github.com/wolffshots/homebrew-tap), so it
works on Intel and Apple silicon Macs and on Linux, with no Gatekeeper
quarantine step.

The tap tracks the latest tag:
[![latest release](https://img.shields.io/github/v/release/wolffshots/fftui?label=latest)](https://github.com/wolffshots/fftui/releases/latest)
Upgrade an existing install with:

```sh
brew update && brew upgrade fftui
```

Since v0.13.0 the fixed per-cycle fee is dated. Capitec cuts the SWIFT/admin
fee from R500 to R350 on **1 October 2026**, so a cycle that starts on or after that
date is modelled at R380 (admin R350 + instant EFT R30) instead of R530. Cycles
that started earlier keep the R530 they were billed, so their gross and spread
columns still match the statements. See [Fee model](#fee-model-fee-ladder-and-capital-projections)
for the full waterfall.

### Scoop (Windows)

```powershell
scoop bucket add wolffshots https://github.com/wolffshots/scoop-bucket
scoop install wolffshots/fftui
```

Installs the prebuilt Windows x86-64 binary from the latest release via
[wolffshots/scoop-bucket](https://github.com/wolffshots/scoop-bucket), which
picks up new tags automatically. Upgrade an existing install with:

```powershell
scoop update; scoop update fftui
```

Then create the config file (`%AppData%\fftui\config.env`) with
`fftui --init-config`; see [Credentials](#credentials).

### Prebuilt binaries

Download the binary for your platform from the [latest release](https://github.com/wolffshots/fftui/releases/latest):

| Platform | Asset |
|---|---|
| Linux x86-64 | `fftui_<version>_linux_amd64` |
| Windows x86-64 | `fftui_<version>_windows_amd64.exe` |
| macOS (Apple silicon) | `fftui_<version>_darwin_arm64` |

On Linux/macOS, make it executable and check it runs:

```sh
chmod +x fftui_*            # the file you downloaded
./fftui_* --version
```

macOS binaries are unsigned, so the first launch is blocked by Gatekeeper —
right-click → **Open**, or clear the quarantine flag with
`xattr -d com.apple.quarantine fftui_*_darwin_arm64`. To verify a download, run
`sha256sum -c checksums.txt` (Linux) or `shasum -a 256 -c checksums.txt` (macOS).

Prefer to build it yourself? `go install github.com/wolffshots/fftui@latest`
puts the binary in `$(go env GOPATH)/bin`.

## Run

The examples below run from a source checkout (`go run .`); with an installed
binary, use your `fftui` executable in its place.

```sh
# Offline / dev — read from the CSV export:
go run . --csv testdata/cycles.csv

# Live — pull from the brokerage API (default when --csv is omitted).
# Easiest: put credentials in a .env file (gitignored), then just run:
cp .env.example .env       # then edit .env with your email + password
go run .
```

Build a binary with `go build -o fftui .`.

### Date window

`--from` / `--to` (YYYY-MM-DD) restrict **every** view — table, analytics,
charts, and the web UI — to cycles whose start–end span overlaps the window
(a cycle straddling a bound stays in). Either side may be omitted for an open
bound; the active window is shown next to the tab bar.

```sh
go run . --from 2026-03-01                  # this SA tax year onward
go run . --from 2026-01-01 --to 2026-06-30  # H1 2026 only
```

Inside the TUI, `w` opens a window editor (`from..to`, either side optional,
empty shows all) that re-cuts the already-loaded data instantly — no refetch.
Flags/config seed the initial window; `w` adjusts it for the session.

To make a window stick between sessions, set `FF_FROM` / `FF_TO` in `.env` or
the user config file (`fftui --init-config`); an explicit flag still overrides,
so `--from=""` clears a configured bound for one run.

### Auto-refresh

By default the data only changes when you ask it to — at startup and on `r`.
`--refresh-interval` (a Go duration: `30s`, `5m`, `1h`; minimum `30s`)
re-fetches automatically on that interval instead, so a session left open on a
shelf monitor stays current. The armed interval is shown next to the tab bar
and `R` pauses/resumes it for the session.

```sh
go run . --refresh-interval 5m     # re-fetch every five minutes
FF_REFRESH_INTERVAL=10m go run .   # or seed it from env/config
```

A background refresh is quiet: no loading screen, and if it fails the last
good data stays on screen with a `⚠ refresh failed` marker on the tab bar
(`r` retries). With `--web --headless` the server re-fetches on the same
interval.

### Credentials

The app reads a **`.env`** file (in the working directory or next to the binary)
on startup; it's gitignored. Real environment variables override it. Values are
literal — no `$` escaping needed.

```
FF_USERNAME=you@example.com
FF_PASSWORD=your-password
```

The app logs in with your email + password (CSRF flow), mints a token, and loads
your cycles. Alternatively set `FF_TOKEN` to a still-valid token to skip login
(they expire ~hourly). `r` in the app re-mints and refreshes.

Since December 2026 the website sends a Cloudflare Turnstile token with each
login. fftui cannot solve that check, so a password login can fail with
`turnstile_verification_failed`. When that happens fftui asks you to paste your
website session instead:

1. Log in on the website in a browser.
2. Open the browser dev tools and go to the Network tab.
3. Pick any request to the login host (`FF_AUTH_URL`; fftui prints it).
4. In its `Cookie` request header, copy the `sessionid` pair
   (`sessionid=...`) and paste it into fftui. The full `Cookie` header also
   works, but a very long paste can be cut off in the terminal.

fftui keeps that session and uses it to get a new token each time the API
rejects the old one. It calls the same endpoint the website uses for this, and
that endpoint has no Turnstile check. You only paste again when the website
ends the session. You can also set `FF_SESSION` to that value. If you leave the
prompt blank, fftui asks for an `arb_auth_token` instead, as before.

fftui reuses a token until the API rejects it, and saves the new token when
the API sends one in the `X-Refreshed-Auth-Token` header. Your client id is
auto-detected from the account after login; set `FF_CLIENT_ID` only to override
it (or if the account has more than one client).

If the account has OTP enabled, fftui prompts for the code (sent via WhatsApp/SMS)
on the terminal before the UI opens. The minted token is then cached (in your OS
cache dir) so later runs skip login, and the OTP, until the API rejects it;
`fftui --logout` clears it and the cached session.

#### User config file

The same keys can live in a per-user config file, which fftui reads at the
**lowest** precedence (flags > real env > `./.env` > exe-dir `.env` > user config).
This is the convenient home for an installed binary — e.g. a Homebrew install
whose executable sits in the Cellar and is wiped on each upgrade. Locations:

- **Linux and macOS:** `$XDG_CONFIG_HOME/fftui/config.env`, defaulting to
  `~/.config/fftui/config.env` when `XDG_CONFIG_HOME` is unset (the gh/lazygit
  convention — used on macOS too, not `~/Library/Application Support`).
- **Windows:** `%AppData%\fftui\config.env`.

Run `fftui --init-config` to write a commented template of every supported key to
that path (parent dir `0700`, file `0600`) and print the location. It never
overwrites an existing file.

#### Fetching the password from a command

Rather than store `FF_PASSWORD` in plaintext, set `FF_PASSWORD_CMD` to a shell
one-liner that prints the password on stdout; fftui runs it (only when
`FF_PASSWORD` is unset) and uses the output, trailing whitespace trimmed. Handy
with a secret manager such as the 1Password CLI:

```
FF_PASSWORD_CMD=op read op://Personal/FutureForex/password
```

The command runs in `sh -c` on macOS and Linux and in `cmd.exe` on Windows.
Quote an argument that contains a space with double quotes. `cmd.exe` ignores
single quotes, so the line below works on every platform:

```
FF_PASSWORD_CMD=op read "op://Personal/Future Forex/password"
```

### Live-source environment variables

| Var | Default | Purpose |
|---|---|---|
| `FF_TOKEN` | — | token (bare or `Token <token>`); skips login if set |
| `FF_SESSION` | — | website session: the `sessionid` pair (or the full `Cookie` header) of a request to the login host (`FF_AUTH_URL`); mints new tokens without a login |
| `FF_USERNAME` / `FF_PASSWORD` | — | mint a token via CSRF login when no token is set |
| `FF_PASSWORD_CMD` | — | shell one-liner that prints the password; used only when `FF_PASSWORD` is unset (e.g. `op read op://Personal/FutureForex/password`) |
| `FF_CLIENT_ID` | auto | client id; auto-detected from the account after login — set to override |
| `FF_BASE_URL` | — | override the data API host |
| `FF_AUTH_URL` | — | override the login host (CSRF + login) |
| `FF_FROM` / `FF_TO` | — | date window (YYYY-MM-DD): only show cycles overlapping `[from, to]`; also `--from` / `--to` |
| `FF_REFRESH_INTERVAL` | `0` | auto-refresh interval (Go duration: `30s`, `5m`); `0` = manual refresh only; also `--refresh-interval` |
| `FF_IDLE_RATE` | `6,2026-09-25:6.25` | idle-cash rate (% p.a.): flat (`6.25`) or a dated schedule (base rate, then `YYYY-MM-DD:rate` per change); also `--idle-rate` |
| `FF_TAX_RATE` | `41` | marginal tax rate (%) on returns; also `--tax-rate` |
| `FF_SDA_LIMIT` | `2000000` | annual Single Discretionary Allowance in rand; also `--sda-limit` |
| `FF_AIT_LIMIT` | `10000000` | annual Approval for International Transfer allowance in rand (ex-FIA, `FF_FIA_LIMIT` still read); also `--ait-limit`. SDA+AIT form the planning pool; both `0` hides it |
| `FF_FEE_FIXED` | `530`, `380` from 1 Oct 2026 | fixed third-party fees per cycle in rand; also `--fee-fixed`. Setting it pins one flat fee for every cycle |
| `FF_FEE_VARIABLE` | `0.23` | variable third-party fees as % of cycle capital; also `--fee-variable` |
| `FF_FEE_TIERS` | built-in | FF success-fee tiers as `capital:percent,...`; also `--fee-tiers` |

> Login is a two-step CSRF flow on a separate host that returns an
> `arb_auth_token` and opens a website session. When the token expires, fftui
> mints a new one from the session (`auth/regenerate-arb-otp/`), then falls
> back to a login.

## Web UI

Every view is available in a browser: `--web` serves them alongside the TUI
(the URL is printed before the TUI starts), and `--web --headless` serves them
without the TUI — for leaving fftui running on a home server.

```sh
# Alongside the TUI:
go run . --web

# Headless, reachable from other machines (set a token first — see below):
go run . --web --headless --addr 0.0.0.0:8442
```

Every page works without JavaScript — sort, filter, granularity, the
dead-bucket toggle and the Returns spread scenario all live in query
parameters, so views are bookmarkable.
The refresh button re-pulls from the source (shared with the TUI's `r`).

| Flag / var | Default | Purpose |
|---|---|---|
| `--web` | off | serve the web UI on `--addr` alongside the TUI |
| `--headless` | off | with `--web`: no TUI; runs until SIGINT/SIGTERM |
| `--addr` / `FF_WEB_ADDR` | `127.0.0.1:8442` | listen address |
| `FF_WEB_TOKEN` | — | access token; auth is disabled when unset |

### Access from a phone

Set `FF_WEB_TOKEN` (any long random string) and bind beyond loopback
(`--addr 0.0.0.0:8442`). Then open
`http://<your-machine>:8442/cycles?token=<token>` once on the phone — the
token is exchanged for an `HttpOnly` cookie and stripped from the URL, so it
doesn't linger in the address bar or history. Scripts can send
`Authorization: Bearer <token>` instead. Without a token on a non-loopback
address, fftui prints a loud warning and serves your trading history
unauthenticated — only do that on a network you trust.

### Headless home-server recipe

```sh
FF_WEB_TOKEN=$(openssl rand -hex 24) ./fftui --web --headless --addr 0.0.0.0:8442
```

Headless never prompts for an OTP: there is no terminal to read a code from.
It logs in from `FF_USERNAME`/`FF_PASSWORD`, and if that login fails — wrong
credentials, or an account that requires an OTP — the server starts anyway and
every page shows the failure as its error banner with a retry button. That is
deliberate: exiting would crash-loop a restarting container, and every login
POST texts the account another code. An account with OTP therefore needs a
token seeded from an interactive run (see below) until the web UI grows an OTP
entry page. Add `--refresh-interval 10m` to keep the served data current
without anyone pressing refresh.

### Container

The release workflow publishes a multi-arch image (linux/amd64 and
linux/arm64) to `ghcr.io/wolffshots/fftui` on every `v*` tag, tagged with the
version and `latest`. It is a distroless image running as a non-root user,
with `--web --headless` as the entrypoint, so extra flags append:

```sh
docker run --rm -p 127.0.0.1:8442:8442 --env-file .env \
  ghcr.io/wolffshots/fftui:latest --refresh-interval 10m
```

`docker-compose.yml` in this repo is the server recipe: it reads `.env`,
publishes the port on loopback only, and keeps a named volume on `/data` for
the token cache.

```sh
docker compose up -d
```

Notes:

- **Put a reverse proxy with TLS in front of it.** The compose file publishes
  on `127.0.0.1` for that reason. If you change it to `0.0.0.0`, set
  `FF_WEB_TOKEN` first — without it the container serves your full trading
  history unauthenticated.
- With `FF_WEB_TOKEN` unset the container logs the not-loopback warning at
  every start, because inside its network namespace it really does listen on
  `0.0.0.0` and cannot see that you published the port on loopback. Setting a
  token silences it and is worth doing regardless.
- `TZ` matters. Cycle dates are bucketed against the local calendar day, and a
  container defaults to UTC. The compose file sets `Africa/Johannesburg`.
- **Leave values in `.env` unquoted.** The compose file reads it with
  `format: raw`, which stops Compose expanding `$` inside a value — a password
  containing `$VAR` would otherwise reach the API with that chunk cut out — but
  raw also keeps any surrounding quotes as part of the value. fftui's own
  loader reads unquoted values literally too, so unquoted suits both.
  `format: raw` needs Compose v2.30+; on an older one, replace the
  `path`/`format` lines with plain `env_file: .env` and check that no value
  contains a `$`.
- Compose also auto-loads `.env` to interpolate the compose file itself, so a
  `$` in a value prints a harmless "variable is not set" warning on every
  command. What the container receives is unaffected.
- **OTP accounts**: mint a token on a machine with a terminal
  (`fftui` once, entering the code), then copy
  `~/.cache/fftui/token-*.json` into the `/data/fftui/` volume. The token
  lives about an hour, so this is a stopgap, not a deployment.

## Views

`1` Cycles table · `2` Analytics · `3` Detail · `4` Charts · `5` Live ·
`6` Returns. `?` toggles full help; `w` edits the date window (from any view);
`r` refreshes; `R` pauses/resumes auto-refresh (`--refresh-interval`);
`q` quits.

- **Table** — all cycles; `s`/`S` sort, `/` filter, `enter` opens detail. The
  `Spread%` column is the effective spread the cycle caught (gross earnings
  over capital), modelled from the fee waterfall since the export only carries
  net figures.
- **Analytics** — Year/Quarter/Month/Tax-year (`tab`) buckets with compound +
  annualised columns, a variance strip (`a` toggles active-only vs incl-dead
  buckets), a lifetime money-weighted (IRR) line, a bootstrap 90% band on the
  headline rates, a planning strip (tax-year profit + estimated tax, allowance
  runway, capital sweet spot, fee ladder), a trend strip (return decay test,
  90-day rate/cadence comparison, live market-spread drift), and a ⚠ flag on
  partial periods whose annualised figure is unreliable.
- **Detail** — one cycle, including its gross earnings spread and gross profit
  (both modelled, see the fee model below) and its hold-days ("best-case,
  no-idle") annualisation, explicitly separated from the savings-comparable
  headline rate.
- **Charts** — braille/block sparklines for per-cycle return, monthly annualised
  rate, and cumulative profit.
- **Live** — the in-progress cycle's status, the live market spread and
  exchange rate as history sparklines, and your funds and SDA/AIT balances
  (live source only), plus the account to pay top-ups into. Each allowance
  also shows the breakdown the API reports beside it: unused, reserved and
  used for the SDA; available, pending (with the working days since the
  application) and still-to-apply-for for the AIT.
- **Returns** — what a cycle earns at each capital size at one spread, run
  through the fee waterfall below: gross earnings, third-party fees, gross
  profit, FF's tier share, net profit, net return, the share of the spread you
  keep, and the minimum spread that cycle size must catch to break even. That
  minimum is `variable fee + fixed fee / capital`, so it falls as the fixed fee
  amortises over a bigger cycle and flattens out at the variable fee. FF's
  success fee is a cut of gross profit, so a break-even cycle pays none and it
  drops out of the figure. The row for your current capital is marked. Below
  the ladder every constituent part of the fee figures is spelled out in
  statement order, with the break-even capital for that spread. `tab`
  (`?spread=` on the web) cycles the projected spread through now / lower /
  higher / realised — the live feed, the lowest and highest spread the market
  printed in the last 30 days, and the mean spread your own cycles actually
  caught over the trailing year. CSV mode has no market history, so it offers
  now (which falls back to that trailing mean) and realised only.

## Methodology

**Reporting convention:** every rate is a **nominal annual rate compounded
monthly** (as a bank quotes "6% p.a. compounded monthly"), so the idle account
reads back as exactly its input rate and the figures are directly comparable to
it. Internally the maths uses effective growth factors and converts to the
nominal-monthly quote at the end.

Headline annualised returns compound each cycle (`G = Π(1+rᵢ) − 1`) and annualise
over the bucket's **elapsed calendar days** (not holding days), so idle time
honestly lowers the rate:

```
annualFactor = (1 + G) ^ (365 / calendarDays)
annualised   = 12 × ( annualFactor ^ (1/12) − 1 )      # nominal p.a., monthly
```

On the bundled demo dataset this is **9.78%** (the effective-annual equivalent is
10.23%; the underlying compound growth is 19.42%). The regression tests in
`internal/analytics/analytics_test.go` pin the full set (quarterly variance
8.47% / 9.50% / 2.43pts, etc.).

Three fairness details: a cycle spanning a bucket boundary is **prorated**
across the buckets by days spent in each (growth geometrically, profit
linearly); **trading days are distinct calendar days** with a cycle open, so a
same-day rollover counts once; and ⚠ **partial buckets are excluded from the
variance stats** — their exploding `^(365/days)` figure is flagged unreliable
in the table, so it doesn't feed the mean/median/std either.

### With-idle annualised

Each bucket and the lifetime footer also show an **annualised rate that credits
idle cash** — on every calendar day the capital is *not* in a trade it earns the
configurable idle rate (`--idle-rate`, % p.a. compounded monthly, set to your
reserve-bank rate: default 6%, then 6.25% from 2026-09-25). A dated schedule
credits each idle day at the rate in force that day, and the headers show the
current rate. So the return is the arb spread while trading and the
idle rate otherwise:

```
idleDaily    = (1 + idle/12) ^ (12/365)                    # monthly-compounded, per day
periodFactor = Π(1+rᵢ) × idleDaily ^ (calendarDays − tradingDays)
annualised   = 12 × ( (periodFactor ^ (365/calendarDays)) ^ (1/12) − 1 )
```

On the demo dataset this lifts 9.78% → **15.13%** at 6%. An empty (no-trade) period
collapses to exactly the idle rate (6.00%). The arb-only columns are unchanged next
to it.

### After-tax effective return

A final **`Net@41%`** column (and footer figure) applies a configurable marginal
tax rate (`--tax-rate`, default 41%) to all returns — both arb profit and idle
interest are taxable, so each is scaled by `(1 − tax)` before annualising. This is
the true take-home. On the demo dataset: 15.13% (with idle) → **8.91%** after tax;
the arb-only after-tax figure is 5.77%. So the progression shown is:

```
annualised 9.78%  →  +idle 15.13%  →  net@41% 8.91%
```

All three coexist; nothing is replaced. Zero rates collapse every overlay back to
the arb-only number.

### Bootstrap band (how solid is the headline rate?)

Under the IRR line, a **bootstrap 90% band** resamples the per-cycle returns
with replacement (10,000 draws, fixed RNG seed so the figures don't jitter
between refreshes) while holding the observed timeline — calendar span,
trading days, cycle count — fixed, then reports the 5th–95th percentile of the
recomputed lifetime arb-only and net (take-home) rates. Read it as "given this
many cycles of this variability, the headline rate could plausibly have landed
anywhere in this band". Cadence variability is deliberately not resampled, and
the band needs at least 8 cycles to show.

### Trend strip (is the arb decaying?)

Below the planning strip, three decay signals over the trailing year:

- **return trend** — an OLS slope on per-cycle returns over time, quoted in
  percentage points per 90 days, with a t-test: `noise (not significant)`
  until |t| ≥ 2, then `significant decay`/`significant improvement`.
- **90d vs prior 90d** — arb-only annualised and cycle count for the trailing
  90 days against the 90 days before, catching cadence slowdowns the slope
  can't see.
- **market spread** (live only) — the 30-day average arbitrage spread vs the
  365-day average from the market-conditions feed: whether the raw opportunity
  itself is thinning, independent of your execution.

### Full-period floor (pessimistic bound)

For the **in-progress** period, the `Annualised`/`+Idle`/`Net` columns *extrapolate*
the pace so far to a full year. Below the table, a floor callout instead shows the
**guaranteed-minimum** outcome: the actual trades so far plus idle for the entire
remainder of the period, computed over the full calendar span with **no
extrapolation**:

```
floor = withIdle(G, tradingDays, fullPeriodDays, idle)     # remainder = idle days
```

Because the real remainder will contain more (profitable) trades that replace idle
days, the actual period should meet or beat this. Example (2026, as of 2026-07-10):
floor **11.47%** +idle / **6.76%** net, versus the extrapolated 16.48% / 9.71%. For
a completed period there is no remainder, so its floor equals its realised
with-idle / net figures. The callout follows the active sub-tab (current
year/quarter/month) and is especially useful for short partial buckets where the
extrapolated figure is flagged ⚠ unreliable.

### Planning strip (tax year, SDA runway, capital sweet spot)

Below the variance stats the analytics view shows three planning figures:

- **Tax year** — the `Tax year` granularity buckets on the South African tax
  year (1 March – end February, labelled by the year it ends: TY2027 = 1 Mar
  2026 – 28 Feb 2027). The planning strip separately shows taxable profit for
  the *current* tax year using **realisation accounting** — a cycle's whole
  profit lands in the tax year its end date falls in, which is what a
  provisional return needs (the rate buckets instead prorate boundary-spanning
  cycles, so the two can differ slightly) — times `--tax-rate` for the
  estimated tax owed.
- **Allowance runway** — every cycle sends its `ZAR in` offshore afresh, so
  each consumes that much annual exchange-control allowance again. Future
  Forex trades against the **combined pool** — the clearance-free SDA
  (`--sda-limit`, default R2m — doubled from R1m in the 2026 Budget, effective
  8 April 2026 per SARB Exchange Control Circular 6-2026) plus the AIT
  (`--ait-limit`, default R10m, released by the SARS clearances FF files for you) —
  R12m/year combined. With the live source the strip uses Future Forex's own
  figures instead: its annual caps, its `sda_used`, and the SDA it holds
  reserved against cycles in flight, which it shows beside the usage. The
  configured limits then only apply in `--csv` mode, where usage is inferred
  by summing the year's cycle `ZAR in`s. Either way the strip shows
  usage, remaining, and the projected exhaustion date at the year-to-date pace.
- **Capital sweet spot** — `(sda+ait) / cycles-per-year` (trailing 365 days):
  the per-cycle capital above which the combined allowance runs out before the
  year does. Below it, an extra rand compounds through every cycle (≈ avg
  return × cycles/yr per year, gross); above it, extra capital only ever earns
  the idle rate, because the allowance — not capital — is the binding
  constraint on annual profit (`max gross ≈ avg return × (sda+ait)`).

### Fee model (fee ladder and capital projections)

The capital figures in the planning strip are **fee-aware**. Each cycle's fee
waterfall (verified to the cent against real cycle statements) is:

```
gross earnings  = capital × market spread        # from live trade rates
− third-party   = fixed rand (bank admin R500 + instant EFT R30 = R530;
                    admin falls to R350 for cycles starting 1 Oct 2026,
                    so R380)
                + variable × capital (bank exchange + offshore fees ≈ 0.23%)
= gross profit
− FF success fee = gross profit × tier(capital)  # 35% ≥R100k · 33% ≥R150k ·
                                                 # 30% ≥R200k · 28% ≥R300k · 25% ≥R400k
= net profit
```

FF's share is a cut of **gross profit** — what is left after the third-party
fees — never of the earnings or the capital, and a losing cycle pays no success
fee. The fixed fee is keyed on the cycle **start date**, so historic cycles
keep the R530 they were billed and their gross/spread columns still invert
correctly, while the Returns ladder and the planning projections switch to
R380 on 1 October 2026. The waterfall was checked against four real cycle
statements and matched
them to the cent; across them the variable third-party fees ran 0.228%–0.235%
of capital, so a modelled net profit is good to about ±1%. The regression tests
use synthetic cycles in those bands.

Because the fixed fees dilute and the FF tier falls as cycle capital grows,
the net return per cycle **improves with size**. The Returns view projects the
whole ladder at the current spread. The planning strip backs the
average market spread out of the trailing cycles through this waterfall, then
projects net returns at other capital sizes: the `fee ladder` line shows your
current tier vs the top tier and the modelled net-return-per-cycle at each,
and the `+R100k` figure prices extra capital including tier crossings (above
the sweet spot only the fee-position improvement remains, since deployment is
allowance-capped). All parameters are configurable (`--fee-fixed`,
`--fee-variable`, `--fee-tiers "100000:35,...,400000:25"`) because FF can
revise the schedule; only the 35% and 30% tiers are corroborated by statements
on file, the rest follow FF's published table.

### Money-weighted (IRR)

The analytics view also shows a lifetime **money-weighted** rate (XIRR). The
headline figures above are *time-weighted* — every cycle counts equally
regardless of size — while the IRR weights each stretch by the capital actually
in it, so it tracks what your specific rands earned across deposits and
withdrawals. External flows are inferred from the cycle series: each payout is
assumed to sit at 0% until redeployed, and any gap between a cycle's `ZAR in`
and the cash on hand is a deposit (or withdrawal). With clean full reinvestment
(each `ZAR in` = previous `ZAR out`, as in the demo dataset) the intermediate
flows vanish and the IRR equals the arb-only annualised (9.78%); the two
diverge only when capital jumps between cycles. Quoted in the same
nominal-monthly convention, arb-only (no idle credit).

## Test

```sh
go test ./...
```

## Layout

```
main.go                      flag parsing, source selection, program start
internal/model/              Cycle, CSVSource, live API source (+ auth)
internal/analytics/          bucketing, annualisation, variance (+ regression tests)
internal/data/               Service: fetch/cache seam shared by both front ends
internal/format/             pure text formatters (money/percent/sparklines)
internal/ui/                 root model, table/analytics/detail/charts/live/returns views
internal/webui/              the browser front end (--web): handlers + templates
testdata/cycles.csv          reference export used by tests
Dockerfile                   multi-arch image; entrypoint is --web --headless
docker-compose.yml           server recipe: .env, loopback port, token volume
```
