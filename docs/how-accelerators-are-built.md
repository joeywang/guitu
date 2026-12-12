# How "return to China" accelerators are usually built

Date: 2026-12-01. Study notes from a conversation about the Transocks category. This is general engineering knowledge of how such clients and networks are built. No vendor publishes its internals, so nothing here is a confirmed teardown of Transocks or any other product.
Sections 3 and 4 were added on 2026-12-03 without a conversation behind them. The figures first marked **verify** were checked against sources that day; the results and links are in section 5. What remains marked **unverified** found no source.

## 1. Overview

These products are a split tunnel proxy system in four parts: a client that captures traffic, a rule engine that decides what goes to China, a tunnel across the ocean, and exit servers inside mainland China. The code is mostly assembled from well known open source pieces. The network in the middle is where the money and the quality go.

```
 your device                overseas entry      middle mile        mainland exit
+--------------------+     +--------------+   +--------------+   +--------------+
| capture traffic    |     | node near    |   | premium line |   | server with  |
| rules: China or    |---->| the user     |-->| or cloud     |-->| a China IP   |--> Bilibili
| direct?            |     | (LA, London) |   | backbone     |   | (Shanghai)   |
+--------------------+     +--------------+   +--------------+   +--------------+
        |
        +--> everything else goes direct, untouched
```

### 1.1 Capturing traffic on the device

| Level | How | Covers |
|---|---|---|
| Browser extension | The browser's proxy setting, driven by a rule script (a PAC file) | Web pages only |
| System tunnel | A virtual network interface (a TUN device) that the operating system sends packets into. iOS and macOS use Network Extension, Android uses VpnService, Windows uses Wintun | Every app |
| Router | The same tunnel software running on the router | Every device at home, including TVs |

A system tunnel receives raw IP packets, but proxies work with connections. A piece called "tun2socks" converts between them. This is what makes mobile apps much more work than an extension. Section 2 covers it.

### 1.2 Deciding what goes to China

This is the "smart mode" in the apps. The engine combines three kinds of rule:

- **By domain:** a maintained list such as `bilibili.com` and `music.163.com`.
- **By IP range:** public lists of mainland China address blocks, so anything going to a Chinese IP is tunneled.
- **By app:** on Android, only chosen apps go into the tunnel.

DNS is the subtle part. Chinese sites give different answers depending on where the question comes from, so the lookup must happen inside China. The usual trick is "fake IP": the client answers DNS itself with a placeholder address, remembers which domain it stood for, and lets the exit server do the real lookup.

### 1.3 The tunnel protocol

"Self developed private protocol" in marketing usually means a known design with custom wrapping. The common bases are WireGuard, Shadowsocks, Trojan and VLESS. The cores that implement them (sing-box, Xray, mihomo) are open source and are embedded in many commercial clients.

Long distance links to China lose packets at peak hours. Products add tricks for that: UDP based transport such as QUIC or KCP, sending redundant data so lost packets can be rebuilt, and many connections sharing one tunnel.

### 1.4 The network in between

This is the real differentiator.

- **Cheap way:** the client connects straight to the mainland server over the public internet. It works at quiet times and stutters in the evening.
- **Good way:** the client connects to an entry node near the user, which forwards over a private or premium line (IPLC, IEPL, CN2) to the mainland exit. This is expensive and is what "VIP lines" sell.

Exit servers sit in mainland data centers, usually spread across the three big carriers (Telecom, Unicom, Mobile) and several cities.

### 1.5 The control plane

Ordinary web backend work:

- accounts, devices, plans and billing
- a node list with health and load, and a rule list, both pushed to clients as configuration
- node selection, where the client pings candidates and picks the best
- usage accounting per user
- probes that check whether each service still unlocks, and rotation of exit IPs when a site blocks one

### 1.6 How our prototype differs

| Usual product | Our prototype |
|---|---|
| System tunnel on every platform | Browser extension only |
| Rules by domain, IP and app | Domain list only |
| Fake IP DNS | Not needed: with an HTTPS proxy the exit resolves names itself |
| Custom UDP protocol | Plain HTTPS proxy |
| Entry node plus premium line | Direct to the mainland exit, accepting worse peak quality |
| Hundreds of nodes | Two to four |

That is why it fits in four weeks. The cost is that it only covers the browser, and evening video quality is the first thing that will hurt.

## 2. The device side in depth

The job is three steps: get the traffic out of the apps, turn it into something a proxy can carry, and send it to the server without catching your own tunnel in the trap.

### 2.1 Path 1: browser extension

The browser already has a proxy setting. The extension only sets it.

1. The extension hands the browser a small rule script. For each request the browser asks it: "proxy or direct?"
2. For a matching site, the browser opens a connection to the proxy server and says "connect me to `bilibili.com`". The proxy does the name lookup and the connection from inside China.
3. The extension answers the proxy's password prompt.

No packet handling, no DNS trick, no operating system permission. The limit is that only the browser is covered.

### 2.2 Path 2: system tunnel, for every app

```
 app (Bilibili)
    |  ordinary network call
    v
 operating system routing table --- "send these addresses to the virtual interface"
    |
    v
 TUN device (virtual network card; delivers raw IP packets to our program)
    |
    v
 userspace network stack ("tun2socks"): rebuilds packets into connections
    |
    v
 rule engine: China or direct?
    |                         \
    v                          v
 tunnel protocol to server     plain socket straight out the real network card
```

#### Step 1: the virtual interface

A TUN device is a fake network card. The operating system sends packets into it, and our program reads them as raw bytes.

| Platform | API | Notable constraint |
|---|---|---|
| iOS | Network Extension, a "packet tunnel provider" that runs as a separate process | A memory cap on that process: 15 MiB up to iOS 14.8 and 50 MiB from iOS 15, as stated by an Apple engineer on the developer forums, who warns it may change. Go based cores have to be tuned to fit |
| macOS | Network Extension, same model | Needs Apple's entitlement and notarization |
| Android | `VpnService` | The user sees a system consent dialog. Per app selection is built in |
| Windows | Wintun driver (from the WireGuard project) plus route changes | Needs administrator rights to install |
| Linux and routers | `/dev/net/tun` | Needs root |

#### Step 2: packets back into connections

The core difficulty. Apps think in connections ("open a stream to this site"). A TUN device gives loose packets. Proxies want connections again.

So the client runs its own small TCP/IP stack in user space. It pretends to be the remote server, completes the handshake with the app, and reassembles the byte stream. Then it opens a matching connection through the tunnel and copies bytes both ways. This component is called tun2socks. Common implementations use lwIP (a small C stack) or gVisor's netstack (Go).

UDP has no connections, so the client keeps a table of "who sent what to where" and expires entries after a quiet period. Video calls and games depend on this part being right.

#### Step 3: knowing the domain

A packet carries only an IP address, but the rules are written by domain. Two techniques recover the name:

- **Fake IP:** the client answers DNS itself with a placeholder address from a reserved range and remembers "this placeholder means `bilibili.com`". When a packet arrives for the placeholder, it knows the domain.
- **Sniffing:** read the site name from the first bytes of the connection, where TLS states it in clear text.

#### Step 4: not catching yourself

The tunnel's own connection to the server must go out the real network card. If it falls back into the TUN device, traffic loops forever.

- Android: call `protect()` on the socket.
- iOS and macOS: the system excludes the extension's own sockets.
- Windows and Linux: bind the socket to the physical interface, or add a specific route for the server address.

#### Step 5: split routing at the system level

Two ways to keep non China traffic out of the tunnel:

- **Route based:** only install routes for China address ranges, so other packets never enter the TUN device. Cheap, but a few thousand routes, and no domain rules.
- **Capture all, decide inside:** take everything, and let the rule engine send most of it straight back out. Flexible, but every packet costs CPU and battery.

Most products do the second, plus Android's per app list so only chosen apps enter at all.

### 2.3 The details that eat the time

- **MTU:** the tunnel adds overhead, so packets must be smaller. Set it wrong and some sites hang at random.
- **IPv6:** if only IPv4 is tunneled, apps may quietly use IPv6 and bypass the tunnel, so the site still sees a foreign address.
- **Network changes:** moving from WiFi to mobile data must reconnect in a second or two without the user noticing.
- **Sleep and background limits:** phones kill or suspend the tunnel process; it has to recover cleanly.
- **Kill switch:** whether to block traffic when the tunnel drops. For this category it matters less than for a privacy VPN, since direct traffic is the normal case.

### 2.4 How real clients are assembled

A thin native shell per platform around one shared core.

| Layer | Typical choice |
|---|---|
| Core (protocols, rules, DNS, tun2socks) | An open source Go core such as sing-box or mihomo, compiled as a library |
| Bridge to mobile | `gomobile` bindings into Swift and Kotlin |
| User interface | Native, or Flutter across platforms; Electron or Tauri on desktop |
| Config | The server sends a JSON config; the shell passes it to the core |

A small team writes the shell, the account screens and the config service, and leans on the core for steps 2 to 5. Writing your own stack is rare and seldom worth it.

### 2.5 What this means for our prototype

The extension avoids steps 1 to 5 entirely. If the prototype works and phones come next, the realistic route is Android first (no organization account needed, per app selection built in) with sing-box as the core, then iOS once there is a company to hold the Apple account.

## 3. Routing and DNS rules in depth

The rule engine answers one question for every new connection: tunnel, direct, or block. Getting it wrong in one direction wastes paid bandwidth; in the other, the site still sees a foreign address and the product "does not work".

### 3.1 How a rule list is evaluated

Rules are an ordered list. The first match wins, and a final rule catches everything else.

```
 new connection (domain if known, IP, port, app)
    |
    v
 1. private and local addresses        -> direct
 2. the tunnel server's own address    -> direct   (section 2.2, step 4)
 3. app is on the per app list?        -> continue, else direct   (Android)
 4. domain rules  (exact, suffix, keyword)  -> tunnel or direct
 5. IP rules      (address ranges)          -> tunnel or direct
 6. final rule                              -> direct
```

For a "return to China" product the final rule is direct, because the user lives abroad and most of their traffic should not move. A product for people inside China has the opposite default. That one line is most of the difference between the two categories.

| Rule type | Matches on | Good for | Weakness |
|---|---|---|---|
| Exact domain | `api.bilibili.com` | Precise control | Misses new subdomains |
| Domain suffix | anything ending `.bilibili.com` | The normal choice | A shared CDN domain may serve other sites too |
| Domain keyword | name contains `bilibili` | Catching odd names | False matches |
| IP range | destination inside a listed block | Apps that connect by IP with no lookup | Lists go stale; CDNs outside China are missed |
| Country of IP | a database lookup, "is this address in China?" | One rule covers a whole country | Too broad: tunnels things that never needed it |
| App | the package that opened the socket | Phones | Not available in a browser extension |

Large lists are compiled, not scanned. Domain suffixes go into a trie keyed from the right hand label, and IP ranges into a radix tree, so a lookup costs the length of the name, not the length of the list.

### 3.2 Gate and media: the split that decides the cost

A streaming service makes two kinds of request.

| Kind | What it is | Size | Checks region? |
|---|---|---|---|
| Gate | Page, sign in, the API call that returns a play address | Kilobytes | Yes, usually here |
| Media | The video or audio segments from a CDN | Almost all of the bytes | Sometimes, by a signed address or by the caller's IP |

If the region check happens only at the gate, the client can tunnel the gate and fetch the media directly from wherever the user is. Bandwidth cost falls by an order of magnitude. If the CDN also checks, or the address it hands out only resolves well inside China, media must go through the tunnel too.

This is per service and changes without notice, which is why the Guitu rule file carries `gate`, `media` and `route_media` for each service, and why "can media go direct?" is one of the week 0 gate tests. It is unverified for every service on the list.

### 3.3 Why DNS is the hard part

Three separate problems hide under "DNS".

**The answer depends on who asks.** Chinese services resolve names through systems that look at where the question came from and return a server near the asker. Ask from London and you may get an overseas edge that serves the international catalogue, or a slow path back to China. So for a tunneled domain the lookup has to happen in China, at the exit.

**The lookup itself leaks or lies.** If the device asks its normal resolver, the question travels outside the tunnel, takes time, and returns an answer chosen for the wrong place.

**The rule engine needs the name, but packets carry addresses.** Section 2.2 step 3 covered this.

The approaches, from simplest to most involved:

| Approach | How it works | Used where | Cost |
|---|---|---|---|
| Let the proxy resolve | The client sends the name to the proxy (`CONNECT bilibili.com:443`) and never looks it up | HTTP and SOCKS5 proxies, so every browser extension | None. Only works when the app speaks to a proxy by name |
| Fake IP | The client answers every lookup at once with a placeholder from a reserved block, remembers which name it stands for, and resolves for real only at the exit, or locally if the rule says direct | System tunnels; the default in mihomo and sing-box setups | Apps that cache the placeholder after the tunnel stops break until their cache clears; tools like `ping` show nonsense |
| Split DNS | Two upstream resolvers. Names on the China list go to a resolver reached through the tunnel; the rest go to the local one | Older clients, routers | The first connection waits for a real lookup across the ocean |
| Resolve both and compare | Ask both resolvers, keep the China answer only if it is a China address | Clients for users inside China | Slower, and aimed at a different problem (poisoned answers) |

Fake IP wins on phones because the app gets its answer in under a millisecond and no real lookup happens on the device at all. The placeholder block comes from `198.18.0.0/15`, which RFC 2544 reserves for benchmarking network devices, so no real site lives there. The sing-box documentation shows the whole `/15`; the mihomo sample config uses `198.18.0.1/16`, half of it.

### 3.4 Ways the rules get bypassed

| Leak | What happens | Usual fix |
|---|---|---|
| IPv6 | Only IPv4 is captured; the app prefers IPv6 and goes around | Capture IPv6 too, or answer no IPv6 address for tunneled names |
| Encrypted DNS in the browser | The browser asks a public resolver over HTTPS and ignores the system resolver, so fake IP never sees the name | Sniff the name from the TLS hello instead; or block the well known resolver addresses so the browser falls back |
| QUIC | Video apps use HTTP/3 over UDP; a TCP only tunnel misses it or carries it badly | Carry UDP properly, or block UDP 443 so the app falls back to TCP |
| Hard coded IPs | The app never does a lookup | IP range rules |
| Encrypted client hello | The site name in the TLS hello is hidden, so sniffing fails | Rely on fake IP. A 2025 study found that China's censorship of encrypted DNS indirectly impairs encrypted client hello, so it is of limited use there; how often Chinese services offer it is **unverified** |

None of these touch the browser extension path. The browser asks the PAC script with the full host name before it does anything else, and the proxy does the lookup. The extension's one equivalent risk is WebRTC, which can open UDP connections that ignore the proxy setting; that matters for calls, not for streaming.

### 3.5 Keeping the list alive

Services add domains, move CDNs and change their checks. A product in this category lives or dies on how fast its list follows.

- The list is data served by the API with a version number, never code shipped in the app, so a fix does not wait for a store review.
- Probes (section 10 of `design.md`) show that a service broke. They do not show which new domain caused it; that still takes a person with a browser's network panel.
- A common source of fixes is users: a "this site does not work" button that sends the domains the page tried to reach.

### 3.6 What this means for our prototype

The extension uses the simplest row of every table above: suffix rules only, the proxy resolves, no fake IP, final rule direct. What it gives up is everything outside the browser. The first thing a phone client would add is fake IP DNS and IP range rules, and both come ready made in sing-box.

## 4. The network and node side in depth

The client decides what to send. The network decides whether a video plays at nine in the evening. This side is mostly buying decisions and operations, with little code.

### 4.1 Why the public route is bad at night

China's three carriers connect to the rest of the world through a small number of international gateways, and the cheap default routes across them are heavily oversubscribed. In the mainland evening, packet loss on those routes rises from near zero to several percent. TCP reads loss as congestion and slows down sharply, so a few percent of loss can cost most of the speed.

The traffic direction matters too. A "return to China" user downloads video from China to abroad, so the congested direction is China outbound, and the mainland server's upload bandwidth is what gets billed.

### 4.2 Carrier routes

| Route | Carrier | What it is | Evening quality | Price |
|---|---|---|---|---|
| 163 backbone (AS4134) | Telecom | The default international route | Poor | Cheapest |
| CN2 GT | Telecom | Premium backbone inside China, shared on the international leg | Middling | Moderate |
| CN2 GIA (AS4809) | Telecom | Premium the whole way | Good | High |
| AS4837 | Unicom | Default route, generally less loaded than Telecom's | Fair | Low to moderate |
| AS9929 | Unicom | Premium backbone | Good | High |
| CMI (AS58453) | Mobile | Mobile's international arm | Fair to good, varies by region | Moderate |
| IPLC or IEPL | Any | A private leased circuit that never touches the public internet | Best and constant | Highest, sold per Mbps per month |

The network numbers are confirmed against the public routing registry: AS4134 is China Telecom's backbone, AS4809 its "Next Carrying Network" (CN2), AS4837 China Unicom's backbone, AS9929 is registered as "China Netcom Backbone", and AS58453 is China Mobile International. What the registry does not say is which route is premium. The quality and price columns, the GT and GIA split, and AS9929 being Unicom's premium route are reseller and community knowledge, **unverified** here. The shape is what to keep: each carrier has a cheap crowded route and a dear quiet one, and resellers name their plans after them.

### 4.3 Topologies

```
 A. direct          user ------------------ public internet ------------------> mainland exit

 B. relay           user --> entry node near user ==== premium line ==========> mainland exit

 C. private line    user --> entry node abroad ~~~~ leased circuit ~~~~ node in China --> exit
```

| Topology | Latency and loss | Monthly cost | Who uses it |
|---|---|---|---|
| A. Direct | Good off peak, poor at peak | Lowest: only the exit server | Free tiers; our prototype |
| B. Relay over a premium route | Steady | Middle: exit, entry nodes, premium bandwidth | Paid tiers of most products |
| C. Leased circuit | Best | Highest: the circuit is the main expense | "VIP" and gaming lines |

An entry node near the user helps for a second reason. The long leg then runs between two servers the operator controls, where it can use a protocol and tuning that tolerate loss, while the user's device speaks plain TLS over a short clean path.

### 4.4 Coping with loss on the long leg

| Technique | Idea | Trade |
|---|---|---|
| BBR congestion control | Estimates bandwidth from delivery rate and does not treat every loss as congestion | A kernel setting on the server; free. Helps the direction that server sends |
| QUIC or another UDP transport (Hysteria, TUIC) | Own congestion control in user space, tuned to push through loss | UDP is sometimes throttled by carriers; aggressive sending is unfriendly to the link |
| KCP | Retransmits early and often | Its own README states the trade: 10 to 20 percent more bandwidth than TCP for 30 to 40 percent lower average delay |
| Forward error correction | Sends extra parity packets so lost ones are rebuilt without a resend | Constant overhead, even when nothing is lost |
| Multiplexing | Many streams share one long lived tunnel | No handshake per request; one stalled packet can hold up every stream on TCP |

Marketing words such as "private protocol" and "intelligent acceleration" usually mean some mix of these.

### 4.5 The exit node

The exit is the only part that must be inside mainland China, and it is where the constraints pile up.

- **Real name registration.** Renting a mainland server needs verified identity; foreigners register with a passport, and some providers want a mainland phone number or a company.
- **Bandwidth is the bill.** Mainland bandwidth is priced far above overseas bandwidth, per Mbps per month or per gigabyte. The figures collected for this project are in `research/technical.md`.
- **Data center addresses get recognised.** Streaming services can tell a cloud address from a home broadband one and may refuse or degrade it. Operators answer by rotating addresses, by buying ranges that look residential, or by placing boxes on home broadband, which has its own legal and reliability problems. Whether the Guitu target services refuse cloud addresses is a week 0 gate test and is unverified.
- **Carrier spread.** An exit on Telecom reaches Telecom hosted services best. Products keep exits on all three carriers and in several cities, both for speed and because some content is licensed by province.
- **Licensing.** Carrying traffic across the border as a business is regulated telecom activity in China. This is the lawyer question in the gate tests and no engineering choice removes it.

The exit should refuse everything it does not need to carry. A node that tunnels to any destination becomes an open proxy for abuse and a much larger legal exposure. The Guitu node allows port 443 to listed domains only, for that reason.

### 4.6 Running a fleet

| Concern | Usual answer |
|---|---|
| Which node does a user get | The API returns a few candidates; the client measures a handshake to each and picks the fastest, repeating now and then |
| Load | Each node reports open connections and bytes; the API stops handing out a full node |
| A service blocks an exit address | Probes notice; the address is swapped and the node returns to the pool |
| Credentials | Short lived and signed, so a node checks them without calling home and a leaked one dies in minutes |
| Abuse | Caps on connections and speed per user, a destination allowlist, a daily allowance |
| Deploys | Drain a node (no new connections), wait, replace; one binary and one config file per node |
| What is logged | Bytes per user for billing. Destinations are not needed and are a liability to hold |

### 4.7 Rough cost shape

For a direct topology the monthly cost is almost entirely exit bandwidth:

```
 cost per user  ≈  (hours watched × bitrate)  ×  share of bytes that must go through the tunnel  ×  price per GB
```

The middle term is the gate and media split from section 3.2. If media goes direct, a user costs cents a month and a low price works. If all media must be tunneled, one heavy viewer can cost more than the subscription. That single unknown decides the business model, which is why it sits ahead of everything else in the gate tests. The arithmetic with real prices is in `research/technical.md`.

### 4.8 What this means for our prototype

Guitu is topology A with one node, no premium route and no loss handling, and the node currently runs on a laptop outside China. The code already has the fleet pieces that cost nothing to add early: signed short lived credentials, per user caps, usage reports, an allowlist, and probes with stored history. What it lacks is everything that costs money: a mainland exit, a second carrier, and a relay for the evening.

## 5. Sources checked

Checked on 2026-12-03 by a research pass that opened each page.

| Claim | Result | Source |
|---|---|---|
| `198.18.0.0/15` is reserved for benchmarking | Confirmed; reserved by RFC 2544, listed in RFC 6890 | https://www.rfc-editor.org/rfc/rfc6890 |
| sing-box fake IP range | `198.18.0.0/15` in the documentation example | https://sing-box.sagernet.org/configuration/dns/fakeip/ |
| mihomo fake IP range | `198.18.0.1/16` in the sample config | https://wiki.metacubex.one/en/config/dns/ |
| iOS packet tunnel memory cap | 15 MiB to iOS 14.8, 50 MiB from iOS 15; stated on the forums, no official documentation found | https://developer.apple.com/forums/thread/73148 |
| AS4134 and AS4809 are China Telecom's backbone and CN2 | Confirmed | https://bgp.he.net/AS4134, https://bgp.he.net/AS4809 |
| AS4837 is China Unicom's backbone | Confirmed | https://bgp.he.net/AS4837 |
| AS9929 is Unicom's premium route | Registered as "China Netcom Backbone"; premium status not confirmed | https://bgp.he.net/AS9929 |
| AS58453 is China Mobile International | Confirmed | https://bgp.he.net/AS58453 |
| KCP spends 10 to 20 percent more bandwidth | Confirmed, with 30 to 40 percent lower average delay | https://github.com/skywind3000/kcp |
| Encrypted client hello in China | Indirectly impaired by encrypted DNS censorship; no direct block reported | https://petsymposium.org/foci/2025/foci-2025-0016.php |

Not checked against any source: the evening loss figures in 4.1, the quality and price columns in 4.2, and the cost comparisons in 4.3. Treat those as the general picture, not as measurements.
