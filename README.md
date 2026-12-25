# Roaster

A conference kiosk that reads a developer's public GitHub activity and prints
them a roast on thermal paper. Built for the Upgaming stand: a visitor types
their handle, the audit runs while they watch, and an 80mm receipt comes out
with a QR code to the digital version and the open roles.

Three Go binaries, each a single executable. `kiosk` also needs the Microsoft
Edge WebView2 Runtime, which ships with Windows 11. The front end is plain HTML,
CSS and JavaScript with no build step.

| | Runs on | What it is |
|---|---|---|
| `kiosk` | the stand | The Windows application a visitor sees. Starts `roaster` and shows its page. |
| `roaster` | the stand | The page, the receipt designer, the hidden menu and the printer. |
| `roastd` | a server | The roast service: reads GitHub, has the verdict written. The only place the keys live. |

## How the printing works

A receipt is a document of blocks, flattened to fixed-width lines. The printer's
own font only knows code page 437, so by default the text never goes to it as
text. Every line is drawn here with fonts built into the binary and sent as a
raster, so an accented name, an em dash or a Georgian commit message prints as
written. Go Mono
sets the look; DejaVu Sans Mono, Noto Sans Georgian and Noto Sans fill in
what it lacks. The contribution calendar and the worst commit are drawn as
graphics. Logos use the same raster command, and the QR code the printer's own.

`/preview.png` is the sample receipt dot for dot as the printer gets it, drawn
from the same rasters as the ESC/POS job. The designer page sets its mock-up in
the same fonts.

The printable width is 48 columns of 12 dots, 576 dots across an 80mm head.
Narrower heads take 42 and 58mm paper 32, set in the hidden menu. Two columns are
held at each edge as a margin.

## Running it

```sh
go run ./cmd/roaster
```

Then open <http://localhost:3000>. That is the receipt designer: it renders the
document, shows the paper length and job size, and prints.

Settings live in `roaster.json` beside the binary. Copy `roaster.example.json`
to start. The file is gitignored because it is per device.

A packaged install cannot keep them there, because Windows mounts an MSIX
read-only. So the app writes wherever it can: the folder it runs from when that
is writable, which is the copied folder on a stand, and `%LOCALAPPDATA%\Roaster`
when it is not, which is every packaged install. Settings, event files, logs and
the terminal token all follow it, and the first line of each log says which
folder won. Whatever the package carries is copied out there on first run, so
the `roaster.json` that goes into the package is what a fresh device starts
with.

`addr` binds to loopback. A stand sits on venue wifi, and anything reachable
there could drive the printer. Widen it only for a deliberately hosted setup.

## Printing

Pick a printer in the designer. Six transports:

| Spec | Use |
|---|---|
| `browser` | Web Serial, straight from the page. Nothing installed on the device. |
| `tcp:192.168.1.50:9100` | A networked ESC/POS printer. |
| `usb:/dev/usb/lp0` | A USB printer on Linux, via the usblp character device. |
| `win:Receipt` | A Windows spooler queue, raw datatype. |
| `lp:Receipt` | A CUPS queue on macOS or Linux. |
| `file:receipt.bin` | Writes the raw ESC/POS job to a file, replacing it each time. For inspecting a job without a printer. |

A receipt counts as printed only when the printer has finished with it, as far
as the transport can tell:

- `win:` follows the job through the queue. One that is not printing is cancelled
  and reported, so it cannot come out later for another visitor.
- `tcp:` asks about paper and the cover first, tries the connection for a few
  seconds, and waits for the printer to confirm. A printer that never answers
  status questions is sent the job unconfirmed.
- `lp:` and `usb:` only report that the bytes were taken.

A visitor whose receipt failed can try as often as they like, and it prints by
itself once the printer reports it is well again. After a print that seemed to
work, one more is offered. `/health` carries what the printer reports as
`printerProblem`.

`browser` is the one that makes a hosted deployment work: a page in Chrome or
Edge, served over HTTPS or from localhost, driving the printer itself.

The Windows app is not that. It draws the page in WebView2, and Web Serial
there depends on the runtime version: newer runtimes offer `navigator.serial`
and older ones do not. The page checks for it and shows the Web Serial option
only when it is there. Do not rely on it. The app prints through the server
beside it: `win:` for a spooler queue, `tcp:` for a networked printer.

Press **Print test slip** before trusting a new printer. It costs 90mm of paper
and proves the three things a printer can silently fail at: raster printing,
which carries every line of text, the drawn fonts, and the native QR command.

By default the stand draws every letter itself and sends it as a picture, the
same way the logo goes, so the printer's own font is never used. Some printers
ship with a font that prints every letter as a solid black block while the logo
and the QR come out fine. If a printer's font is known to be good, the hidden
menu can switch to **Letters in the printer's own font**, which sends a much
smaller job (`"text": "font"` in the settings file). That font only carries
code page 437, so anything past it prints as `?`. The contribution calendar and
the worst commit stay drawn either way.

## Windows kiosk mode

`scripts\kioskmode.bat`, as administrator, locks the device to the stand with
Windows' own kiosk mode, Assigned Access. It builds both binaries, installs them
to `%ProgramFiles%\Roaster`, and names `kiosk.exe` in the Assigned Access
configuration. Restart and the device comes up on the stand, above the lock
screen, with the Assigned Access lockdown policies on. Windows starts the app
again whenever it closes.

| Command | What it locks |
|---|---|
| `scripts\kioskmode.bat` | An account Windows makes and signs in by itself after every restart. |
| `scripts\kioskmode.bat Stand` | The existing standard account `Stand`. Administrators are refused. |
| `scripts\kioskmode.bat off` | Nothing. The device signs in to Windows again after a restart. |

It needs Windows 11 21H2 or later, on Pro, Enterprise, Education or IoT
Enterprise. Earlier versions can run only a store app or Edge as the kiosk.
`scripts\check.bat` names the edition and says whether the configuration is set.
Ctrl+Alt+Del leaves the kiosk.

Run it again to ship a new build if you have a keyboard and admin rights on the
device. It stops the running stand, copies the new binaries over the old ones,
and sets the same configuration again. The hidden menu is the route without
either; see Updating a locked stand below.

The picker in Settings, Accounts, Set up a kiosk never lists this app. It offers
Edge and store apps, and `Set-AssignedAccess` takes the same two. A desktop
application counts as neither, even inside an MSIX. The configuration that does
take one, `KioskModeApp v4:ClassicAppPath`, goes in through the MDM bridge, and
the bridge answers only to SYSTEM. So `scripts\kioskmode.ps1` runs itself a
second time as SYSTEM for that step, through a scheduled task it deletes
afterwards.

Settings, events, logs and the terminal token live in `%ProgramFiles%\Roaster`,
beside the binaries. A standard account cannot normally write to Program
Files, so the install script grants Modify on that folder to the kiosk account
alone, by its SID, once the account exists. No other user or group gets it. That
grant is also what lets the hidden menu update the stand in place. The log to
read is `kiosk.log` in the same folder.

Do not combine it with `scripts\lockdown.bat`. Both sign an account in by
itself and both decide what it runs. Run `scripts\unlock.bat` before switching
to kiosk mode.

### Updating a locked stand

Push a tag and `.github/workflows/release.yml` builds and publishes it, in
about 3 minutes:

```
git tag v1.4.0
git push origin v1.4.0
```

On the stand, open the hidden menu (five taps on the mark, then the code), go
to Software, and press Check for updates. If a newer build is out, press
Install. A server-only change restarts the app in seconds; a change to
`kiosk.exe` reboots the device, since that is the window doing the showing.

If the new `roaster.exe` fails to start three times in a row, the launcher
puts the previous build back by itself, no operator required.

To undo an update that runs but is not wanted, press **Go back to the previous
version** in the same section. It shows once the menu has installed an update,
and the device reboots onto the build from before it. Settings stay as they are.

The release workflow signs `SHA256SUMS` with an ed25519 key held in the
`UPDATE_SIGNING_KEY` secret and publishes `SHA256SUMS.sig` beside it. The stand
checks that signature before it downloads or swaps anything. Put the key's
public half in `signingPublicKey` in `internal/update/update.go`; while that
value is empty, every in-app update is refused. `scripts\kioskmode.bat` with a
download is not covered: Windows PowerShell 5.1 has no ed25519, so that path
checks the SHA-256 hashes from the release over TLS but not the signature.

Local builds report version `dev` and always see a release as newer, since a
build made straight from source has no version of its own to compare.

### The MSIX

`scripts\package.bat` still builds a signed MSIX, for putting the app in Start
on a device that is not locked down. Kiosk mode does not use it. If the package
is installed on a kiosk, remove it, because its startup task races the kiosk for
the screen. `scripts\kioskmode.bat` warns when it finds one.

To put the MSIX on a device with no terminal, package once on a machine with Go,
then copy two files out of `build\`. Both install by double clicking:

1. `Upgaming.cer`, install to **Local Machine**, then **Trusted People**.
2. `UpgamingRoaster.msix`, then Install.

## The hidden menu

A device locked to this one app still has to be serviceable, so everything an
operator would otherwise open Windows for is in the kiosk.

Type the code into the username field and press the arrow. It opens the menu
instead of running an audit. Tapping the mark five times within three seconds
brings up a keypad, which is the way in from a screen with no input on it.

Five wrong codes and the menu stops opening for a minute. The stand's server
enforces that too, per remote address, and answers 429 until the minute is up.
A username that is not a run of four to eight digits never costs a round trip.

The code is `adminPin` in `roaster.json`. It ships as **1379**, which is in a
public repository and therefore worth nothing. Change it before an event: the
menu can reboot the machine.

It shows the terminal, event, printer, wireless state, roasts printed, uptime
and the last error, and lets you choose a printer and connect it, send a test
slip, reprint the last receipt, scan and join a wireless network, switch or
create an event, set the terminal number, choose the social the stand roasts,
restart the app, exit the kiosk, reboot, or shut down.

Anything that would end the event asks twice and forgets after five seconds, so
a stray touch cannot reboot the stand.

### The camera

A stand on the questions pack can put the visitor's photo on their receipt.
It is off until **Camera** in the menu turns it on. After the last answer the
visitor takes a photo or goes on without one.

The photo goes on the paper only. The page holds it until the receipt prints or
the visitor leaves, and sends it to the stand's own server with the print
request. It is never saved, never sent to the roast service, and missing from
the share page and from a reprint. Windows keeps a copy of a print job if
**Keep printed documents** is on for the printer, so leave that off.

The stand keeps the last result in `last-receipt.json` beside its settings, so
**Reprint the last receipt** works after a restart. The photo is not in it. The file also carries the ticket
number the short receipt prints: every result takes the next one, printed or not,
and without the file the count starts again at 1.

The menu also sets:

1. Where the camera is, so the arrow points visitors at it.
2. The picture's rotation, for a device mounted on its side.
3. Which camera to use, when the device has several.

**Photo look** chooses how the photo is drawn. **Original** keeps the picture as
the camera sees it. The improved looks are made for thermal paper: they light the
face, sharpen it, keep texture in dark hair and fade the background to white.
**Print every look to compare** prints one test photo in all of them, so pick the
best on the stand's own paper.

**Photo size** is large, medium or small, all in the same fine dots. A printer on
a serial cable can run out of data part way through a large photo and stop, which
leaves a white line across it. Medium is the default.

**Test camera** shows the live picture, takes a test photo and prints it. If the
camera does not open for a visitor, they get their result without a photo and
the menu's last error says why. A browser only allows the camera on `localhost`
or over https.

## Events

Each conference is one JSON file. The receipt headline, logo, divider
characters, call to action, hiring line, share URL and kiosk palette all come
from it, so a new event is a file rather than a code change.

Defaults are compiled into the binary. Anything in `events/` overrides them by
code. Use the **New event** form in the designer to write one, or copy
`events/example-event.json` by hand.

A questions scenario can show its own moving pictures:

```json
"art": {
  "left": "https://cdn.example.com/watcher.png",
  "middle": "https://cdn.example.com/traveller.png",
  "right": "https://cdn.example.com/officer.png",
  "flyer": "https://cdn.example.com/airship.png"
}
```

`left` and `right` stand at the foot of the start screen, in the snow. `middle`
stands between them under the button, or beside it on a wide screen. `flyer`
hovers above the headline, then flies back and forth across the questions. Draw
it facing right; it is mirrored on the way back. Leave any of them out. Use
https links to images with a transparent background. The stand keeps its own copy
of every image an event links to, in `pictures` beside the settings, so they show
at once and without internet after the first load. To change an image, give the
new one a new link.

The first start on a new version downloads the event files from GitHub by itself,
as **Refresh events from GitHub** does, and keeps trying until the internet is up.
Files of the same name on the stand are replaced.

## The Windows app

`kiosk.exe` is the stand. It is an ordinary Windows application with its own
window, icon and taskbar identity, and it draws the kiosk page itself: no
browser to close, no address bar to reach, one thing to open. It starts
`roaster.exe` beside it and keeps that running.

It fills the screen and has no title bar, because a visitor has no use for one.
It is an ordinary window underneath: Alt+Tab reaches it and Alt+F4 closes it.
Holding the screen is kiosk mode's job, and it does that job to whatever
application it is given. `-window` opens it with a title bar instead, which is
what the designer does.

The app closes one gap itself. A three-finger swipe down would minimise the
stand and leave a visitor on the Windows desktop. While it fills the screen, the
app turns Windows' three-finger gestures off, and it comes back to the front if
it is minimised or the desktop or Task View covers it. Some Windows builds only
read the gesture setting at sign-in. **Exit kiosk** in the hidden menu closes the
app and puts the setting back.

| What goes wrong | What it does |
|---|---|
| The server exits | Starts it again, three seconds later. |
| The server is not answering | Holds a waiting screen, on brand, until it does. |
| The server comes back | Opens the page again. |
| The page loses the server | Reloads itself, which the page has always done. |

No context menu, no zoom, no developer tools, and the built-in error page is off
so a server that is down reads in our words rather than Microsoft's. Nothing
else is taken away.

It needs the Microsoft Edge WebView2 Runtime, which Windows 11 ships and Edge
keeps updated on Windows 10.

Run `run.bat` once. It installs Go if needed, builds, and starts the stand.
After that:

| | What it does |
|---|---|
| `kiosk.bat` | The stand. |
| `preview.bat` | The receipt designer, at a size you can work in. |
| `stop.bat` | Stops everything, for when closing the window is not enough. |

Flags, if you need them: `-preview` opens the designer, `-window` gives it a
title bar and a size rather than the screen, `-url` overrides the address,
`-shell` tells it Windows started it in place of the desktop, so leaving puts
the desktop back.

For a hosted deployment, only `kiosk.exe` and a `roaster.json` holding
`kioskUrl` need to be on the device.

## Locking the device to it

`scripts\lockdown.bat`, run once as administrator, gives the whole account to
the stand:

1. `kiosk.exe` replaces the desktop for that account. No taskbar, no start menu
   and nothing else running, because nothing else is started. The app itself
   stops nobody reaching Windows, so this route is weaker than kiosk mode and
   is here for editions that have no kiosk mode.
2. The account signs in by itself, so a power cut ends with the stand back up.
3. Windows starts the shell again whenever it exits, which is the watchdog for a
   crash at four in the morning.
4. Task manager, the lock screen, password changes and notifications are off.
5. The screen never sleeps, the disk never spins down, USB never suspends, and
   Windows Update never reboots under a visitor.

It asks for a nightly reboot time on the way through; Enter means never. Two
things it cannot set, both firmware: restoring power state after a cut, and
booting with no keyboard attached.

Automatic sign-in as it stands needs a blank password on that account. Windows
stores a real one in clear text, so either clear the password or use Sysinternals
Autologon, which keeps it in the LSA secret store.

Three ways back out: **Exit kiosk** in the hidden menu, which starts the desktop;
`scripts\unlock.bat`, which undoes all of it; or holding Shift while signing in,
which skips the automatic sign-in.

`scripts\autostart.bat` is the lighter version: the stand starts at sign-in and
Windows is otherwise untouched.

## Reading GitHub

`internal/github` reads one account in four queries sent at once. A stand has a
queue in front of it, and the difference between one round trip and five is the
difference between a visitor watching the screen and a visitor watching the
floor. REST
would need a call for the profile, one for the repositories, one per repository
for commits and one for the contribution calendar. GraphQL answers the same in
four queries, and the handle travels as a variable rather than as text spliced
into the query.

Two details in there are load-bearing. GitHub hands commit timestamps over in
UTC with the author's offset dropped, so hours are read on the stand's clock.
"Three in four of your commits happen after midnight" therefore means after
midnight at the stand, so it is a fact about the author's timezone as much as
about the author. And commits by other people are dropped, because somebody
else's commit message is theirs to answer for, unless GitHub attributed nothing
in that repository at all, in which case the owner keeps the lot.

The same request lists the top level of every repository it reads, which is how
a missing README is counted. A repository only counts as having none when that
is certain: a README of any spelling at the top, or a `.github` or `docs` folder
GitHub would also look in, and it has one. For an account with little else
public, the missing READMEs are often the truest line on the receipt, so the
rule errs toward never accusing anyone on a guess.

`internal/metric` turns that into the six rows the receipt is laid out for.
Every one of them is arithmetic over fetched facts. Nothing is estimated and
nothing is asked of a model, because a receipt someone photographs and shows to
the person next to them has to survive being checked.

See it on a real account:

```sh
export GITHUB_TOKEN=...   # no scopes needed; everything read is public
go run ./cmd/roaster -facts torvalds
```

It prints the gauges, the score and how long GitHub took. The token is read from
the environment and nowhere else: a flag would put it in shell history and in
the process list of a machine other people use.

## Reading LinkedIn

A stand set to LinkedIn in the hidden menu asks for a first and last name
instead of a handle. The visitor picks themselves from the public profiles that
name matches, and the audit plays as a profile review: the person up top, one
panel at a time under them, and the verdict as a post. Each panel stays up long
enough to read, so the reading takes about 43 seconds however fast the roast
comes back.

LinkedIn has no official API that finds a member by name or reads another
member's profile. Sign In with LinkedIn returns a name and a photo, and its data
portability API serves only members in the EEA and Switzerland. So profiles
come from a data vendor behind `linkedin.Source`, and two vendors in a
`linkedin.Failover` give each one eight seconds before the other is asked.

`internal/linkedin` measures what the profile claims: titles with rank in them,
jobs left inside 18 months, roles with no description, skills no job mentions
and buzzwords in the headline. The model writes in the voice of a burnt out
recruiter. It sees the headline, the About, the roles and the skills, and never
the name, the photo or the location.

`LINKEDIN_SOURCE=demo` on the roast service serves three made-up profiles, so
the whole flow runs before a vendor is signed up. A stand on the `demo` source
plays them too. `LINKEDIN_OPT_OUT` lists profile references that are never
read and never shown in a search.

A new social is a pack in `internal/roast/pack.go` and a provider behind the
router. The pack carries everything the stand shows for it: how a visitor names
their account, the copy, the progress steps and whether the reading plays as a
terminal or as a feed.

## The roast service

`cmd/roastd` is the real roaster, and the only place the model key and the GitHub
token exist. A stand posts a handle with its terminal token and gets the audit
back as a stream. The kiosk's `remote` provider already speaks it, so pointing a
stand at the service is two settings:

```json
{ "provider": "remote", "remoteUrl": "https://roast.example.com/roast" }
```

and the terminal's token, written with `roaster -set-token`.

Run it with the settings in `.env.example` set in the environment:

```sh
go run ./cmd/roastd
```

### What it does with a handle

1. **Reads the account** in four GraphQL requests sent at once, so a busy
   account stays under GitHub's ten seconds a request.
2. **Measures it.** The six gauges, the score and the action items are
   arithmetic, and they reach the screen the moment GitHub answers.
3. **Asks for the words.** A model writes every line that is not a number:
   the verdict, the archetype under the score, the strengths, the action items
   and the lines under each finding. It works at low effort because a queue is
   waiting, and it answers in a fixed JSON shape. Every writer whose key is set
   is available, and the stand's hidden menu picks one by name:

   | Menu name | Key | Model |
   |---|---|---|
   | `openai-terra` | `OPENAI_API_KEY` | `gpt-5.6-terra`, or `OPENAI_MODEL` |
   | `openai-luna` | `OPENAI_API_KEY` | `gpt-6-luna`, the cheap option |
   | `openai-mini` | `OPENAI_API_KEY` | An old saved name for `openai-luna` |
   | `grok` | `XAI_API_KEY` | `grok-4.6`, or `XAI_MODEL` |
   | `anthropic` | `ANTHROPIC_API_KEY` | Claude Opus 5 |
   | `jev` | `TYPESAFE_API_KEY` | `jev-1.14.0`, or `JEV_MODEL` |

   Jev writes no text. On a questions scenario it picks the outcome that fits
   the answers, and the outcome prints exactly as the event file has it. On a
   scenario with `levels`, the answers' total score sets the level and Jev
   picks among that level's outcomes only. Each outcome's `about` tells Jev
   who lands there; without one, Jev reads the label and verdict. A pick that
   fails or takes over 2 seconds falls back to the level's first outcome, or
   to the points on a scenario without levels. On GitHub and LinkedIn, a
   stand set to `jev` gets the default writer.

   A stand that has chosen nothing gets the first key found, in the order
   OpenAI, xAI, Anthropic. A stand that names a writer whose key is not set is
   told the model is not configured. Every OpenAI request goes with `store`
   off, so a visitor's account is not kept on OpenAI's side past the reply.
4. **Prints regardless.** A page that is slow, refused, unreadable or never
   asked for is written from the numbers instead, and a single bad line keeps
   its stock one. Those lines are true because they only say what was
   measured. The only thing that ends an audit early is GitHub itself, since
   without the account there is nothing true to print.

### Holding up under a crowd

- **A repeat costs GitHub nothing and still gets a new joke.** An account is
  read once and kept for ten minutes; the verdict is written fresh every time. A
  visitor who walks away mid-audit is usually back a second later, so the audit
  runs to the end and their account is already read when they return.
- **A crowd costs one read.** Five stands typing the speaker's handle at the same
  moment share a single GitHub request.
- **Load is bounded.** Sixteen audits run at once across every stand. A request
  that cannot get a slot within ten seconds is told the service is busy, rather
  than left hanging, and every audit is capped at fifty-five seconds.
- **Each stand is limited.** A burst of six, then one every three seconds, which
  no queue of humans reaches and a stolen token does.
- **It holds no state it cannot lose.** The account cache is in memory. Scale it
  by running more copies behind a load balancer. A deploy lets running roasts
  and the archive writes they started finish before it stops, for up to 75
  seconds.
- **Every audit logs its cost.** GitHub reports each query's cost and the
  remaining hourly budget in the same response, so the log shows how close the
  token is to its limit rather than leaving it to be estimated.

### The archive

With `STRAPI_URL` and `STRAPI_TOKEN` both set, `roastd` saves every finished roast
to a Strapi instance as an entry in its `roast-entries` collection. That entry
serves the share page the receipt's QR code points at. If either variable is
unset, nothing is saved, the log says so at start, and share links do not open.

Each entry holds the handle, the roast (score, verdict, label, gauges, action
items, strengths, findings, habits, story, worst commit and contribution
calendar), the event code, the terminal number, the pack, and the feed of
commit messages shown while the audit ran. The service sends it after the
visitor has the roast, so a slow or failing Strapi costs the share page and
never the receipt. When a stand reports the receipt printed, the entry is
marked printed.

`roastd` never deletes an entry and sets no expiry. Retention is whatever your
Strapi does, so delete entries there when an event ends, and tell visitors that
their handle and roast are stored.

### What keeps it safe

- **The model sees the work and nothing about the person.** No name, bio,
  employer, location or follower count, and not even the handle. It cannot make
  a joke about what it was never given.
- **Account text is treated as hostile.** Commit messages and repository names
  are written by whoever wants to write them, including someone hoping to make
  the stand say something it should not. They are capped, stripped of control
  characters, and fenced into a block the model is told is data; angle brackets
  are swapped for lookalikes, so nothing can close that block early.
- **What comes back is checked.** Links and swearing never reach paper. The
  model's line is thrown away and the numbers write it instead, so a false alarm
  costs a tamer joke and nothing more.
- **A refusal stays a refusal.** If the model declines a roast, the numbers
  write the tamer line. No second model is asked to try again.
- **Never the same joke twice.** The model is shown what this account was told
  on earlier visits and the last twelve lines the queue read, and told to share
  none of their jokes. The prompt also rules out the stock lines that fit anyone.
  When the numbers write the line instead, each gauge has several to rotate
  through, so the fallback does not repeat either.
- **Anyone can opt out.** `ROAST_OPT_OUT` lists handles that are never read at
  all.
- **Stands prove who they are.** Terminal tokens are compared as digests in
  constant time, and the log names a stand by a fingerprint of its token, never
  the token.

## Credentials

No model key ever goes on a kiosk device. With `"provider": "remote"` the
device posts a handle to `remoteUrl` and relays what comes back. The model key
and the GitHub token live on `roastd`, read from its environment, and on no
machine a visitor can touch. See `.env.example`.

The device carries one credential: a terminal token, stored in `terminal.token`
in the folder above and encrypted with Windows DPAPI so the file is useless on
another machine. Write it with `roaster -set-token`, which reads from standard
input to keep it out of shell history. A packaged install needs the token put
where it reads from, as the same Windows user:

```
roaster.exe -set-token -state %LOCALAPPDATA%\Roaster
```

It is gitignored and never appears in a settings file.

That token should be worth nothing to steal: scope it to the roast endpoint
alone, rate limit it, expire it with the event, and issue one per terminal so a
lost device is one revocation rather than a rotation. DPAPI does not stop
someone who boots the kiosk account, which auto-login hands them, so revocation
is the real protection and encryption is defence in depth.

## Regenerating the logo

```sh
python3 tools/svg2raster.py logo.svg 144 internal/ui/assets/logo.png
```

Thermal paper has one ink, so the SVG is flattened, filled with the even-odd
rule, supersampled and thresholded to 1 bit.

## Licence

MIT for the source code, see [LICENSE](LICENSE).

The receipt fonts in `internal/receipt/fonts/` keep their own licences, carried
inside each file: Noto Sans and Noto Sans Georgian under the SIL Open Font
Licence 1.1, DejaVu Sans Mono under the Bitstream Vera licence. Go Mono comes
from `golang.org/x/image` under a BSD licence.

Two other things in this repository are not covered by it. `internal/ui/fonts/integral-*.woff2`
are Fontspring demo builds of Integral CF, a commercial typeface, included so
the kiosk renders as designed on our own hardware. The Upgaming name and mark
are trademarks. Replace both, along with `internal/ui/assets/logo.png` and the
event files, before using this for anything of your own.
