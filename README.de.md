# Tuplekit

[![CI](https://github.com/Musiker15/tuplekit/actions/workflows/ci.yml/badge.svg)](https://github.com/Musiker15/tuplekit/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/Musiker15/tuplekit/badge)](https://scorecard.dev/viewer/?uri=github.com/Musiker15/tuplekit)
[![Lizenz: AGPL-3.0-only](https://img.shields.io/badge/license-AGPL--3.0--only-blue)](LICENSE)

Ein selbst gehostetes Web-Dashboard für PostgreSQL und MariaDB.

Tuplekit soll phpMyAdmin und pgAdmin im Alltag ersetzen: Daten ansehen und
ändern, SQL ausführen, Tabellen entwerfen und den Server verwalten, für beide
Datenbanksysteme in einer Oberfläche. Es läuft als einzelne Binärdatei auf
Debian 13 oder in Docker, hinter Apache2 oder nginx.

Mehrere Benutzer mit Rollen teilen sich eine Installation. Angemeldet wird mit
Passkey, Passwort und TOTP oder über OpenID Connect. Zugangsdaten der
Datenbanken liegen verschlüsselt auf dem Server und gelangen nie in den
Browser. Jede Aktion landet in einem Audit-Log, an das sich nur anhängen lässt.

[English version](README.md)

## Stand

Version 0.2 deckt die tägliche Arbeit mit Daten und den Betrieb von
PostgreSQL- und MariaDB-Servern ab: Objektbaum, Datentabelle, SQL-Editor,
Tabellen-Designer, Import und Export, Funktionen, Trigger und weitere Objekte,
Datenbankbenutzer und Rechte, Serverübersicht, Konfiguration, Wartung, Backups
mit Restore-Test und Abfrageanalyse, bei PostgreSQL außerdem Extensions,
Partitionen, Zeilensicherheit und Standardrechte, dazu Anmeldung, Rollen und
Audit-Log. Komfortfunktionen wie Befehlspalette, Schema-Vergleich und
Replikationsstatus folgen in späteren Meilensteinen. Eine externe
Sicherheitsprüfung hat Tuplekit noch nicht hinter sich; sie ist vor Version 1.0
geplant. Der vollständige Plan steht in [docs/PLAN.md](docs/PLAN.md).

## Schnellstart für Entwickler

Nötig sind Docker und Git. Go und Node laufen in Containern.

```sh
git clone https://github.com/Musiker15/tuplekit.git
cd tuplekit
docker compose up
```

Danach ist die Anwendung unter <http://localhost:8080> erreichbar.

## Dokumentation

| Thema | Link |
| --- | --- |
| Installation | [docs/install.de.md](docs/install.de.md) |
| Konfiguration | [docs/configuration.md](docs/configuration.md) (englisch) |
| Bedienung: Objektbaum, Datentabelle, SQL-Editor | [docs/usage.md](docs/usage.md) (englisch) |
| Entwicklungsumgebung | [docs/development.md](docs/development.md) (englisch) |
| Architektur | [docs/architecture.md](docs/architecture.md) (englisch) |
| Bedrohungsmodell | [docs/threat-model.md](docs/threat-model.md) (englisch) |
| Architekturentscheidungen | [docs/adr/](docs/adr/) (englisch) |
| Glossar für Oberflächentexte | [docs/style/glossary.md](docs/style/glossary.md) |
| Projektplan | [docs/PLAN.md](docs/PLAN.md) |

## Hilfe und Mitmachen

Fragen gehören in die [GitHub Discussions](https://github.com/Musiker15/tuplekit/discussions),
Fehler in die [Issues](https://github.com/Musiker15/tuplekit/issues).
Sicherheitslücken bitte [privat melden](SECURITY.md), nie in einem öffentlichen
Issue.

Beiträge sind willkommen. [CONTRIBUTING.md](CONTRIBUTING.md) beschreibt die
Einrichtung und die Abzeichnung (DCO), die jeder Commit braucht. Für alle
Beteiligten gilt der [Code of Conduct](CODE_OF_CONDUCT.md).

## Lizenz

Tuplekit steht unter der [GNU Affero General Public License v3.0 only](LICENSE).
Wer eine geänderte Fassung für andere betreibt, muss ihnen den Quellcode
anbieten.
