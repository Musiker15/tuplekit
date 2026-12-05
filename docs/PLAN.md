# Projektplan: Tuplekit

Dec 2, 2026 · @Moritz Kohm

## 1. Ziel und Entscheidungen

Tuplekit, ein selbst gehostetes Web-Dashboard, ersetzt phpMyAdmin und pgAdmin im Alltag: Datenarbeit und Serveradministration für PostgreSQL und MariaDB in einer Oberfläche. Gebaut wird erst nach deiner Freigabe dieses Plans.

| Thema | Entscheidung |
| --- | --- |
| Datenbanken | PostgreSQL ab 17, MariaDB ab 10.6 |
| Nicht enthalten | MySQL und SQLite. Die Architektur lässt weitere Treiber später zu. |
| Zielsystem | Debian 13, nativ oder per Docker, hinter Apache2 oder nginx |
| Benutzer | Mehrere Benutzer mit Rollen ab der ersten Version |
| Anmeldung | Lokale Konten mit Passkeys und TOTP, dazu OIDC, ab der ersten Version |
| Host-Agent | Ja, aber erst in Phase 4 |
| KI-Funktionen | Keine |
| Sprachen | Englisch primär, Deutsch von Anfang an |
| Backend / Frontend | Go / TypeScript mit React |
| Lizenz | AGPL-3.0-only, dauerhaft, kein Lizenzverkauf |
| Beiträge | DCO (Signed-off-by), keine CLA |
| Repository | Öffentlich unter dem GitHub-Konto Musiker15, Name: tuplekit |

**Nicht-Ziele:** kein Hosting-Panel, kein Desktop-Client, kein Berichts- oder Diagramm-Baukasten, keine KI-Assistenz.

## 2. Tech-Stack

Das Ergebnis ist eine einzige Go-Binärdatei, in die die Oberfläche eingebettet ist. Genaue Versionsnummern lege ich beim Projektstart fest, nachdem ich die dann aktuellen stabilen Versionen geprüft habe.

| Bereich | Wahl | Grund |
| --- | --- | --- |
| Backend | Go, Router `chi`, Standardbibliothek `net/http` | Eine Binärdatei, einfache native Installation, wenig Abhängigkeiten |
| PostgreSQL-Treiber | `pgx` v5 | Ausgereift, unterstützt Streaming, COPY und alle Typen |
| MariaDB-Treiber | `go-sql-driver/mysql` | Standardtreiber, unterstützt MariaDB |
| API | REST mit JSON, beschrieben per OpenAPI; Server-Sent Events für Fortschritt und Live-Daten | Der TypeScript-Client wird aus der Beschreibung erzeugt, Front- und Backend können nicht auseinanderlaufen |
| Frontend | React, TypeScript, Vite | Größtes Ökosystem, viele mögliche Mitentwickler |
| UI-Bausteine | React Aria Components, Tailwind CSS | React Aria liefert barrierefreie Grundbausteine mit Tastatur- und Screenreader-Unterstützung |
| Datentabelle | TanStack Table und TanStack Virtual | Große Tabellen ohne Leistungseinbruch |
| SQL-Editor | CodeMirror 6 | Kleiner und besser per Tastatur und Screenreader bedienbar als Monaco |
| Übersetzungen | ICU MessageFormat über FormatJS | Korrekte Pluralformen und Formate in beiden Sprachen |
| Eigene Daten der App | Eingebettetes SQLite (`modernc.org/sqlite`, reines Go) | Keine zusätzliche Datenbank nötig; nur interner Speicher für Benutzer, Rollen, Verbindungen und Audit-Log |
| Anmeldung | `go-webauthn` (Passkeys), `coreos/go-oidc`, TOTP, Argon2id | Etablierte, gepflegte Bibliotheken |
| Verschlüsselung | XChaCha20-Poly1305 aus `golang.org/x/crypto` | Zugangsdaten liegen nie im Klartext auf der Platte |
| Tests | `go test`, testcontainers-go, Vitest, Playwright, axe-core | Echte Datenbanken im Test statt Attrappen |
| Build und Release | GoReleaser, GitHub Actions, cosign, SBOM mit syft | `.deb`, Tarball und Docker-Image für amd64 und arm64 aus einem Lauf, signiert |

SQLite ist hier nur der interne Speicher der Anwendung. Verwaltet werden SQLite-Datenbanken nicht.

## 3. Architektur

Der Browser spricht nie direkt mit einer Datenbank. Jede Aktion läuft durch den Server, der sie prüft, das SQL erzeugt und den Vorgang protokolliert.

```mermaid
flowchart LR
    browser["Browser<br/>Oberfläche in React"]
    proxy["Reverse Proxy<br/>Apache2 oder nginx, TLS"]

    subgraph server["Tuplekit-Server: eine Go-Binärdatei"]
        direction TB
        api["API<br/>REST mit OpenAPI, Server-Sent Events"]
        auth["Anmeldung und Sitzungen<br/>Passkeys, Passwort mit TOTP, OIDC"]
        authz["Rechteprüfung<br/>Rollen pro Verbindung, Datenbank, Schema"]
        sqlgen["SQL-Erzeuger<br/>Bezeichner maskiert, Werte als Parameter"]
        drivers["Treiber mit Fähigkeiten<br/>PostgreSQL, MariaDB"]
        tasks["Aufgaben<br/>Export, Import, Backup"]
        audit["Audit-Log<br/>nur anhängbar, Hash-Kette"]
        store[("Interner Speicher<br/>SQLite, Zugangsdaten verschlüsselt")]

        api --> auth --> authz
        authz --> sqlgen --> drivers
        authz --> tasks --> drivers
        api -.-> audit
        auth --- store
        audit --- store
    end

    pg[("PostgreSQL 17+")]
    maria[("MariaDB 10.6+")]
    agent["Host-Agent<br/>Phase 4, eigener Prozess"]

    browser -- HTTPS --> proxy -- "127.0.0.1 oder Unix-Socket" --> api
    drivers --> pg
    drivers --> maria
    tasks -. "gegenseitiges TLS, feste Befehlsliste" .-> agent
    agent -.-> pg
    agent -.-> maria

    classDef later stroke-dasharray: 5 5
    class agent later
```

Der gestrichelte Host-Agent kommt erst in Phase 4 und läuft dann als eigener Prozess mit eigenen Rechten.

- **Treiber mit Fähigkeiten:** Jeder Treiber meldet, was der verbundene Server in seiner Version kann. Die Oberfläche zeigt nur diese Funktionen. So gibt es keinen kleinsten gemeinsamen Nenner, und weitere Datenbanksysteme lassen sich später als Treiber ergänzen.
- **SQL entsteht nur im Server:** Formulare senden Absichten („Spalte hinzufügen“), keine SQL-Bausteine. Freies SQL gibt es nur im SQL-Editor.
- **Vorschau gleich Ausführung:** Das angezeigte Statement ist exakt das, was ausgeführt wird.
- **Zwei Arten von Zugangsdaten:** Eine Verbindung nutzt entweder ein hinterlegtes Datenbankkonto oder verlangt von jedem Benutzer eigene Datenbank-Zugangsdaten.
- **Lange Vorgänge als Aufgaben:** Export, Import und Backup laufen im Hintergrund mit Fortschritt, Abbruch und Ergebnisprotokoll.
- **Begrenzter Speicher:** Ergebnisse werden seitenweise geladen und Exporte gestreamt. Der Server hält nie eine ganze Tabelle im Arbeitsspeicher.
- **Host-Agent ohne Shell:** Der spätere Agent kennt nur eine feste Liste von Befehlen und nimmt Aufträge nur vom Server über gegenseitig authentifiziertes TLS an.

## 4. Security und Zero-Trust

Jede Anfrage wird authentifiziert, auf Berechtigung geprüft und protokolliert, egal aus welchem Netz sie kommt. Die Fehlerklassen, die pgAdmin 2026 schließen musste (XSS über Objektnamen, SQL-Injection in Wartungsfunktionen, Befehlsausführung beim Export, Endpunkte ohne Anmeldung), sind hier von Beginn an Prüfpunkte.

### Anmeldung

- Passkeys (WebAuthn) als bevorzugter Weg; alternativ Passwort (Argon2id) mit TOTP und Wiederherstellungscodes.
- OIDC für Authentik, Authelia und Keycloak; Gruppen des Anbieters werden auf Rollen abgebildet.
- Zweiter Faktor ist für Admin-Rollen Pflicht.
- Kein Standardpasswort: Die Ersteinrichtung verlangt ein einmaliges Token, das nur im Server-Log steht.
- Begrenzung von Anmeldeversuchen pro Konto und pro IP.

### Sitzungen

- Sitzungen liegen serverseitig; Cookies mit `__Host-`-Präfix, `HttpOnly`, `Secure`, `SameSite=Strict`.
- Abmeldung nach Inaktivität und nach absoluter Höchstdauer, beides einstellbar.
- Erneute Bestätigung per Passkey oder TOTP vor gefährlichen Aktionen: Datenbank löschen, Rechte ändern, Komplett-Export, Restore.
- Jeder Benutzer sieht seine aktiven Sitzungen und kann sie beenden.

### Rollen und Rechte

- Rollen: Owner, Admin, Developer (Struktur ändern), Editor (Daten ändern), Viewer (nur lesen), Auditor (nur Protokolle).
- Rechte gelten pro Verbindung, Datenbank und Schema. Was nicht erlaubt ist, ist verboten.
- Die Prüfung läuft serverseitig bei jeder Anfrage. Nur-Lesen wird zusätzlich in der Datenbank erzwungen (Read-only-Transaktion oder eigenes Datenbankkonto), nicht nur in der Oberfläche.

### Zugangsdaten der Datenbanken

- Verschlüsselt gespeichert; der Hauptschlüssel liegt außerhalb der App-Datenbank (Datei mit Modus 0600, Umgebungsvariable oder `systemd-creds`).
- Passwörter verlassen den Server nie in Richtung Browser.
- Verbindungen zur Datenbank standardmäßig mit TLS und Zertifikatsprüfung.
- Befehl zum Rotieren des Hauptschlüssels.

### Web- und SQL-Härtung

- Strenge Content-Security-Policy ohne Inline-Skripte, CSRF-Token plus Origin-Prüfung, HSTS, `frame-ancestors 'none'`.
- Objektnamen und Zellinhalte gelten als nicht vertrauenswürdig und werden nie als HTML gerendert.
- Bezeichner werden über Treiberfunktionen maskiert, Werte immer als Parameter übergeben. SQL-Bausteine setzt nur der Server zusammen.
- Externe Programme wie `pg_dump` werden mit Argumentlisten gestartet, nie über eine Shell.
- Verbindungen nur zu Hosts auf einer Erlaubnisliste; kein `COPY ... PROGRAM`, kein `LOAD DATA LOCAL`, keine frei wählbaren Serverpfade über die Oberfläche.

### Audit-Log

- Nur anhängbar und per Hash-Kette gegen nachträgliche Änderung gesichert.
- Inhalt: wer, wann, von welcher IP, auf welcher Verbindung, welches Statement, mit welchem Ergebnis. Werte lassen sich maskieren.
- Export als Datei, Weiterleitung als JSON oder an Syslog, einstellbare Aufbewahrung.

### Schutz vor Bedienfehlern

- Rückfrage bei `UPDATE` und `DELETE` ohne `WHERE`.
- Produktiv-Verbindungen sind farblich und per Text markiert; gefährliche Aktionen verlangen dort das Eintippen des Objektnamens.
- Zeitlimit pro Statement und Zeilenlimit als Voreinstellung.
- Probelauf in einer Transaktion mit Rollback. Bei MariaDB warnt die Oberfläche, weil Strukturänderungen dort nicht zurückgerollt werden können.

### Betrieb und Lieferkette

- Der Dienst lauscht standardmäßig nur auf `127.0.0.1` oder einem Unix-Socket; Proxy-Header zählen nur von eingetragenen Proxys.
- Eigener unprivilegierter Systembenutzer, systemd-Sandboxing; Container ohne Root, mit schreibgeschütztem Dateisystem.
- `govulncheck`, CodeQL, `gosec`, Secret-Scanning und Abhängigkeits-Updates laufen in der CI.
- Releases sind signiert und enthalten eine SBOM.
- Ein Test prüft jeden API-Endpunkt gegen jede Rolle.
- Bedrohungsmodell (STRIDE) als Dokument im Repository, `SECURITY.md` mit privatem Meldeweg.

Vor Version 1.0 empfehle ich eine unabhängige Sicherheitsprüfung. Meine eigenen Tests ersetzen keinen externen Pentest.

## 5. Funktionsumfang nach Wichtigkeit

Die Nummern geben die Baureihenfolge an: Was oben steht, wird zuerst gebaut. Jede Funktion gilt für PostgreSQL und MariaDB, sofern nichts anderes dabeisteht.

### Phase 0: Fundament

Ohne diese Punkte wird keine Funktion gebaut.

1. Projektgerüst, CI, Docker-Entwicklungsumgebung
2. Anmeldung (Passkeys, Passwort mit TOTP, OIDC), Sitzungen, Ersteinrichtung
3. Benutzer, Rollen und Rechteprüfung
4. Verschlüsselter Speicher für Zugangsdaten, Verbindungsverwaltung mit Verbindungstest
5. Audit-Log
6. Grundlayout der Oberfläche, Englisch und Deutsch, Barrierefreiheits-Tests in der CI
7. Installation nativ und per Docker hinter Apache2 und nginx

### Phase 1: tägliche Arbeit

8. Objektbaum: Datenbanken, Schemas, Tabellen, Views, mit Suche
9. Datentabelle: anzeigen, filtern, sortieren, blättern, Zeilen ändern, anlegen und löschen, immer mit SQL-Vorschau
10. SQL-Editor: Hervorhebung, Vervollständigung aus dem Schema, mehrere Tabs, Verlauf, gespeicherte Abfragen, Abbruch laufender Abfragen
11. Tabellen-Designer: Tabellen anlegen und ändern, Spalten, Schlüssel, Fremdschlüssel, Indizes, Constraints, Kommentare
12. Import und Export: CSV, JSON und SQL, gestreamt, auch für große Tabellen
13. Datenbank-Benutzer und Rechte: Rollen und Benutzer anlegen, `GRANT` und `REVOKE` per Oberfläche, mit Klartext-Erklärung jedes Rechts

### Phase 2: Administration

14. Server-Übersicht: aktive Sitzungen und Abfragen mit Beenden, Sperren und wer wen blockiert, Größen von Datenbanken und Tabellen
15. Weitere Objekte: Views, Funktionen und Prozeduren, Trigger, Sequenzen; PostgreSQL: Materialized Views, Typen, Domains, Extensions, Partitionen; MariaDB: Events, Storage Engines
16. Konfiguration ansehen und zur Laufzeit änderbare Werte setzen (`ALTER SYSTEM`, `SET GLOBAL`), mit Erklärung und Hinweis, ob ein Neustart nötig ist
17. Wartung: `VACUUM`, `ANALYZE`, `REINDEX` (PostgreSQL); `OPTIMIZE`, `ANALYZE`, `CHECK`, `REPAIR` (MariaDB)
18. Logische Backups und Restore als Hintergrundaufgaben: `pg_dump`/`pg_restore`, `mariadb-dump`; Zeitplan, Verschlüsselung, Download, Restore-Test
19. Abfrageanalyse: grafischer `EXPLAIN`, häufigste und langsamste Abfragen (`pg_stat_statements`, `performance_schema`)
20. PostgreSQL: Row-Level-Security-Richtlinien, Standardrechte, Anzeige der `pg_hba`-Regeln

### Phase 3: Komfort und Lücken der anderen Tools

21. Befehlspalette, globale Suche über alle Objekte, Tastenkürzel
22. Rückgängig für Datenänderungen über ein Änderungsjournal
23. Schema-Vergleich zwischen zwei Datenbanken mit erzeugtem Migrationsskript
24. ER-Diagramm, zusätzlich als Tabelle für Screenreader
25. Replikation: Status von Streaming- und logischer Replikation, Publications und Subscriptions (PostgreSQL); Replica-Status und Binlog (MariaDB)
26. Datenmaskierung für Viewer-Rollen; Vier-Augen-Freigabe für Änderungen an Produktiv-Verbindungen
27. Benachrichtigungen per Webhook und E-Mail, zum Beispiel bei fehlgeschlagenem Backup

### Phase 4: nach Version 1.0

28. Host-Agent: physische Backups mit Wiederherstellung auf einen Zeitpunkt (`pg_basebackup` mit WAL, `mariadb-backup`), Konfigurationsdateien bearbeiten, Dienst neu starten, Server-Logs lesen
29. Galera-Cluster-Ansicht (MariaDB), Zeitpläne für `pg_cron` und pgAgent (PostgreSQL)
30. Migration zwischen PostgreSQL und MariaDB
31. Weitere Treiber als Module, zum Beispiel MySQL und SQLite
32. Weitere Sprachen

Backups in Phase 2 brauchen noch keinen Host-Agenten: Die Dump-Programme laufen im Dashboard-Prozess und verbinden sich über das Netzwerk mit der Datenbank.

## 6. Oberfläche und Barrierefreiheit

Die Oberfläche folgt einer Regel: Jede Seite hat eine erkennbare Hauptaktion, und jede Aktion zeigt vor dem Ausführen, was sie in der Datenbank tut.

### Aufbau

- Links der Objektbaum: Verbindung, Datenbank, Schema, Objekte.
- In der Mitte der Arbeitsbereich mit Tabs für Daten, Struktur, SQL und Rechte.
- Oben die aktive Verbindung mit Umgebungs-Markierung (Test oder Produktiv) und die Befehlspalette (`Strg+K`).
- PostgreSQL und MariaDB nutzen dieselben Bedienmuster. Funktionen, die ein Server nicht hat, erscheinen nicht.

### Bedienprinzipien

- Verständliche Beschriftung zuerst, Fachbegriff dahinter: „Lesen (SELECT)“.
- Jedes Formular zeigt das erzeugte SQL zum Mitlesen und Kopieren.
- Erweiterte Optionen sind eingeklappt; die Voreinstellungen sind sicher.
- Gefährliche Aktionen nennen die Folge in einem Satz („Löscht 12.480 Zeilen. Nicht umkehrbar.“).
- Leere Zustände erklären den nächsten Schritt.
- Kurze Erklärtexte direkt am Feld, etwa was `WITH GRANT OPTION` bewirkt.

### Gestaltung

- Eigenes Design-System mit festen Werten für Farben, Abstände und Schrift.
- Helles, dunkles und kontrastreiches Thema; folgt der Systemeinstellung.
- Bewegungen werden bei `prefers-reduced-motion` abgeschaltet.
- Volle Funktion auf Desktop und Tablet; auf dem Handy liegt der Schwerpunkt auf Lesen, Überwachen und einfachen Aktionen.

### Barrierefreiheit

Ziel ist WCAG 2.2 Stufe AA, das entspricht den Web-Anforderungen der EN 301 549.

- Alles ist per Tastatur bedienbar, mit sichtbarem Fokus, Sprunglinks und Landmarken.
- Die Datentabelle folgt dem ARIA-Grid-Muster und sagt Zeile, Spalte und Sortierung an, auch bei virtualisierten Zeilen.
- Der SQL-Editor lässt sich per Tastatur verlassen (keine Tab-Falle).
- Keine Information nur über Farbe; Kontrast mindestens 4,5:1; nutzbar bei 200 % Zoom.
- Statusmeldungen laufender Aufgaben kommen über Live-Regionen; Fehlermeldungen sind mit ihrem Feld verknüpft.
- Grafische Ansichten (ER-Diagramm, `EXPLAIN`) haben eine gleichwertige Tabellenansicht.

### Prüfung

- Automatisch in der CI: axe-core auf jeder Seite, dazu Tests, die Abläufe nur per Tastatur durchspielen.
- Von Hand: Tests mit NVDA und Orca vor jedem größeren Release. Diese kann ich nicht selbst durchführen; dafür suchen wir externe Tester.
- Vor Version 1.0 erscheint eine Erklärung zur Barrierefreiheit im Repository. pgAdmin hat bis heute keinen solchen Bericht.

## 7. Sprachen

Englisch ist die Quellsprache, Deutsch ist ab dem ersten Commit vollständig. Die CI schlägt fehl, sobald einem Text die deutsche Übersetzung fehlt.

- Texte liegen in Sprachdateien im ICU-Format, nie im Code; keine zusammengesetzten Satzteile.
- Datum, Zahlen und Größen werden über die `Intl`-Schnittstelle des Browsers formatiert.
- Die Sprache folgt dem Browser und lässt sich pro Benutzer umstellen.
- Der Server liefert Fehlercodes; den Text dazu übersetzt die Oberfläche.
- Deutsche Texte vermeiden die Anrede („Tabelle löschen“ statt „Lösche deine Tabelle“).
- README und Installationsanleitung erscheinen auf Englisch und Deutsch; die übrige Dokumentation zuerst auf Englisch.
- Der Aufbau erlaubt weitere Sprachen ohne Codeänderung.

### Textqualität

Jeder englische Text läuft vor dem Commit durch den Skill `humanizer`, jeder deutsche durch den Skill `menschlich`. Das gilt für Oberflächentexte, Fehlermeldungen, README, Dokumentation, Release Notes und Vorlagen.

- Die Regel gilt für die Arbeit in Claude Code, wo beide Skills installiert sind. Sie steht als verbindliche Anweisung in der `CLAUDE.md` des Repositories.
- Wörtlich übernommene Standardtexte bleiben unverändert: Lizenztext, Code of Conduct, DCO-Text.
- Ein Glossar in `docs/style/` legt wiederkehrende Begriffe und Beschriftungen in beiden Sprachen fest, damit sie einheitlich bleiben.

## 8. Installation und Betrieb

Beide Wege liefern dasselbe Programm: nativ als `.deb` mit systemd-Dienst oder als Docker-Image. In beiden Fällen steht ein Reverse Proxy davor, der TLS übernimmt.

### Nativ auf Debian 13

- `.deb`-Paket für amd64 und arm64; später ein eigenes APT-Repository für Updates.
- Konfiguration in `/etc/tuplekit/config.toml`, Daten in `/var/lib/tuplekit`.
- Eigener Systembenutzer, systemd-Unit mit Sandboxing.
- Für Backups nutzt die native Installation die Client-Pakete des Systems (`postgresql-client`, `mariadb-client`).

### Docker

- Image in der GitHub Container Registry, für amd64 und arm64, ohne Root.
- Beispiel-`compose.yaml` mit Healthcheck, Volume für die Daten und Secrets als Dateien.
- Das Image bringt die Dump-Programme für alle unterstützten Serverversionen mit.

### Reverse Proxy

- Der Dienst lauscht auf `127.0.0.1:<port>` oder einem Unix-Socket.
- Fertige Beispielkonfigurationen für Apache2 und nginx, jeweils für eigene Subdomain und für einen Unterpfad wie `/db`.
- Die Beispiele enthalten die Einstellungen für Server-Sent Events und große Uploads.
- Eine Einstellung `trusted_proxies` legt fest, wessen Weiterleitungs-Header gelten.

### Betrieb

- Einstellungen per Datei oder Umgebungsvariable.
- Ein Befehl `tuplekit doctor` prüft Konfiguration, Schlüssel, Proxy-Header und Erreichbarkeit.
- Updates migrieren die interne Datenbank automatisch und sichern sie vorher.
- Versionen folgen Semantic Versioning; jede Version hat Upgrade-Hinweise.
- Sicherung und Wiederherstellung der App selbst über einen eigenen Befehl.

Ein Punkt, der bei Backups zählt: `pg_dump` muss mindestens so neu sein wie der Server. Die Oberfläche prüft das vor jedem Backup und meldet einen Versionskonflikt verständlich.

## 9. Entwicklung und Tests

Nichts gilt als fertig, bevor es gegen echte Datenbanken getestet ist. Ich führe alle automatischen Tests selbst aus und sage offen, was ich nicht prüfen konnte.

### Entwicklungsumgebung

Ein `docker compose up` startet auf deinem PC alles Nötige:

- die Anwendung mit automatischem Neuladen,
- PostgreSQL 17 und 18, dazu 19, sobald es als stabile Version vorliegt,
- MariaDB 10.6, 10.11, 11.4 und 11.8,
- einen OIDC-Testanbieter (Dex),
- Beispieldaten, darunter eine Tabelle mit 10 Millionen Zeilen.

### Testarten

| Art | Werkzeug | Prüft |
| --- | --- | --- |
| Unit | `go test`, Vitest | Einzelne Funktionen, besonders den SQL-Erzeuger |
| Integration | testcontainers-go | Jede Funktion gegen jede unterstützte Serverversion |
| API-Vertrag | OpenAPI-Prüfung | Server und Client passen zusammen |
| Rechte-Matrix | Eigener Test | Jeder Endpunkt gegen jede Rolle |
| Ende-zu-Ende | Playwright in Chromium und Firefox | Ganze Abläufe in der Oberfläche, auch nur per Tastatur |
| Barrierefreiheit | axe-core | Jede Seite |
| Fuzzing | Go-Fuzzing | Maskierung von Bezeichnern und Werten |
| Last | Eigenes Skript | Speicherverbrauch bleibt beim Export großer Tabellen begrenzt |

### Wo getestet wird

- Claude Code auf deinem PC ist der Arbeitsort. Dort starte ich die Docker-Umgebung selbst und führe vor jedem Push alle Tests aus.
- GitHub Actions ist die verbindliche Prüfung: Kein Merge ohne grüne CI.
- Voraussetzungen auf dem PC: Docker, Git, ein angemeldetes GitHub-CLI (`gh`) und die Skills `humanizer` und `menschlich`. Go und Node laufen in Containern und müssen nicht installiert sein.
- Übergabe: Claude Code kennt diesen Chat nicht. Der freigegebene Plan wird deshalb als `docs/PLAN.md` ins Repository gelegt, und die `CLAUDE.md` verweist darauf.

### Arbeitsweise

- Feature-Branches und Pull Requests, auch wenn ich allein arbeite; Commits nach Conventional Commits mit DCO-Zeile.
- CI bei jedem Push: Linting, alle Tests, Build, Sicherheits-Scans.
- Eine Funktion ist fertig, wenn sie auf beiden Systemen läuft, Tests hat, auf Englisch und Deutsch vorliegt, die Barrierefreiheits-Prüfung besteht, im Audit-Log erscheint und dokumentiert ist.
- Nach jeder Arbeitsphase bekommst du eine Liste aller geänderten Dateien mit vollem Pfad.

Gebaut wird in Claude Code auf deinem PC. Dort stehen Docker und die Skills `humanizer` und `menschlich` zur Verfügung; die `CLAUDE.md` im Repository hält die Regeln dieses Plans für jede Sitzung fest.

### Wann ich dich frage

Ich arbeite selbstständig bis zum nächsten Meilenstein und melde mich nur, wenn du entscheiden musst:

- bei allem, was öffentlich und nicht umkehrbar ist, etwa dem ersten Release,
- bei Abwägungen zwischen Sicherheit und Bequemlichkeit,
- wenn eine Funktion gestrichen oder verschoben werden soll,
- wenn etwas Geld kostet oder Zugriff braucht, den ich nicht habe.

Ich arbeite in Sitzungen, nicht ununterbrochen. Zwischen den Meilensteinen stößt du die nächste Phase an.

## 10. GitHub-Repository

Das Repository unter `github.com/Musiker15/tuplekit` richte ich vollständig ein. Anlegen und mir Schreibzugriff geben musst du; einzelne Einstellungen brauchen Admin-Rechte und damit eventuell ein paar Klicks von dir.

### Dateien im Wurzelverzeichnis

| Datei | Zweck |
| --- | --- |
| `README.md`, `README.de.md` | Was es ist, Screenshots, Schnellstart, Links |
| `LICENSE` | AGPL-3.0, vollständiger Text |
| `CONTRIBUTING.md` | Wie man beiträgt, DCO, Entwicklungsumgebung |
| `CODE_OF_CONDUCT.md` | Contributor Covenant |
| `SECURITY.md` | Unterstützte Versionen, privater Meldeweg für Sicherheitslücken |
| `CHANGELOG.md` | Nach dem Format „Keep a Changelog“ |
| `.editorconfig`, `.gitignore`, `.gitattributes` | Einheitliche Formatierung und saubere Diffs |

### Ordner

- `cmd/`, `internal/`: Go-Code nach üblichem Projektaufbau
- `web/`: Frontend
- `docs/`: Installation, Admin-Handbuch, Architektur, Bedrohungsmodell, Entscheidungsprotokolle (ADRs), Erklärung zur Barrierefreiheit
- `deploy/`: Beispielkonfigurationen für Apache2, nginx, systemd und Docker Compose
- `.github/`: Vorlagen für Fehlerberichte, Funktionswünsche und Pull Requests; Workflows für CI, Release, CodeQL und OpenSSF Scorecard; `dependabot.yml`; `CODEOWNERS`

### Einstellungen

- Schutz für `main`: Änderungen nur per Pull Request mit grüner CI.
- DCO-Prüfung für jeden Commit.
- Private Meldung von Sicherheitslücken, Secret-Scanning und Push-Schutz aktiviert.
- Labels, Meilensteine passend zu diesem Plan, GitHub Discussions für Fragen.
- Beschreibung, Themen-Schlagworte und Vorschaubild.

### Releases

- Versions-Tags lösen den Release aus: `.deb`, Tarball, Docker-Image, Prüfsummen, Signaturen und SBOM.
- Jede Quelldatei trägt einen SPDX-Lizenzvermerk.

### Folge der AGPL für die App

Die AGPL verlangt, dass Nutzer einer laufenden Instanz den Quellcode erhalten können. Die Oberfläche bekommt deshalb im Fußbereich einen festen Link auf den Quellcode der laufenden Version.

## 11. Meilensteine

Sechs Meilensteine führen zu Version 1.0; jeder endet mit einem prüfbaren Ergebnis. Termine nenne ich keine, weil die Dauer davon abhängt, wie oft du Phasen anstoßen und testen kannst.

| Meilenstein | Inhalt (Nummern aus Abschnitt 5) | Fertig, wenn |
| --- | --- | --- |
| M0 Fundament | 1 bis 7 | Anmeldung per Passkey und OIDC funktioniert, Rollen greifen, eine verschlüsselte Verbindung lässt sich anlegen, die App läuft nativ und per Docker hinter Apache2 und nginx, CI ist grün |
| M1 Version 0.1 | 8 bis 12 | Daten ansehen und ändern, SQL ausführen, Tabellen entwerfen, Import und Export auf beiden Systemen |
| M2 Version 0.2 | 13 | Datenbank-Benutzer und Rechte komplett per Oberfläche; ab hier ersetzt das Tool phpMyAdmin und pgAdmin für den Alltag |
| M3 Version 0.5 | 14 bis 20 | Server-Übersicht, Wartung, Konfiguration, Backups mit Restore-Test, Abfrageanalyse |
| M4 Version 0.9 | 21 bis 27 | Komfortfunktionen, Schema-Vergleich, Replikationsstatus, Maskierung, Benachrichtigungen |
| M5 Version 1.0 | Abschluss | Barrierefreiheits-Prüfung mit Screenreader, Sicherheitsprüfung, vollständige Dokumentation auf Englisch, Installationsanleitung auch auf Deutsch |

Nach Version 1.0 folgt Phase 4 mit dem Host-Agenten.

Nach M0 und nach jedem weiteren Meilenstein bekommst du einen Stand zum Ausprobieren und entscheidest, ob es weitergeht.

## 12. Risiken, offene Punkte und Freigabe

Das größte Risiko ist die Sicherheit: Die Anwendung hält Zugangsdaten zu Datenbanken und ist über das Web erreichbar.

### Risiken

| Risiko | Gegenmaßnahme |
| --- | --- |
| Sicherheitslücke in einer App mit Datenbank-Zugangsdaten | Abschnitt 4, Rechte-Matrix-Test, externe Prüfung vor 1.0, Standard-Bindung an `127.0.0.1` |
| Umfang: zwei Systeme mal sieben Serverversionen | Feste Reihenfolge aus Abschnitt 5, Funktionen pro Serverfähigkeit, automatische Testmatrix |
| Ein einzelner Betreuer neben dem Hauptberuf | Kleine Meilensteine, jeder für sich nutzbar; Dokumentation, die Mitwirkende ermöglicht |
| Barrierefreie Datentabelle und SQL-Editor sind technisch schwierig | Bausteine mit nachgewiesener Barrierefreiheit, Tests ab M0 statt am Ende |
| Strukturänderungen in MariaDB lassen sich nicht zurückrollen | Warnung, SQL-Vorschau und empfohlenes Backup vor der Aktion |
| Screenreader-Tests kann ich nicht selbst ausführen | Automatische Prüfung in der CI, manuelle Tests durch externe Tester vor 1.0, Aufruf über das Repository |

### Offene Punkte

- [ ] Domain für „Tuplekit“ prüfen, bevor das Repository öffentlich wird. Die TMview-Suchen nach „Tuplekit“ und „Tuple Kit“ am 2. Dezember 2026 ergaben keinen Eintrag.
- [ ] Leeres öffentliches Repository `Musiker15/tuplekit` anlegen und mir Schreibzugriff geben, sobald der Plan vollständig ist.
- [ ] Tester für die manuellen Screenreader-Tests finden, spätestens vor M5.

Entschieden am 2. Dezember 2026: Name Tuplekit, Lizenzkennung `AGPL-3.0-only`, Frontend mit React, Screenreader-Tests durch externe Tester.

### Freigabe

Freigegeben von Moritz am 2. Dezember 2026. Die Arbeit beginnt mit M0 in Claude Code, sobald das Repository angelegt ist. Spätere Änderungen am Plan werden hier und in `docs/PLAN.md` nachgezogen.
