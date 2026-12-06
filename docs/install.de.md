# Tuplekit installieren

Tuplekit läuft auf Debian 13, entweder aus dem `.deb`-Paket mit systemd oder
als Docker-Container. In beiden Fällen steht ein Reverse Proxy (Apache2 oder
nginx) davor und übernimmt TLS; Tuplekit selbst lauscht nur auf `127.0.0.1`
oder einem Unix-Socket.

[English version](install.md)

> Die `.deb`-Pakete, Archive und Prüfsummen jeder Version stehen auf der
> [Release-Seite](https://github.com/Musiker15/tuplekit/releases), das Image
> heißt `ghcr.io/musiker15/tuplekit`.

## Voraussetzungen

- Ein Hostname mit TLS-Zertifikat, etwa `db.example.com`, oder ein Unterpfad
  einer bestehenden Website, etwa `https://example.com/db`.
- Apache2 oder nginx auf demselben Rechner.
- Die Datenbankserver, die Tuplekit erreichen soll. Sie kommen auf eine
  Erlaubnisliste.

## Native Installation mit dem .deb-Paket

```sh
sudo apt install ./tuplekit_<version>_amd64.deb
```

Das Paket legt den Systembenutzer `tuplekit` an, dazu das Datenverzeichnis
`/var/lib/tuplekit`, die Konfiguration `/etc/tuplekit/config.toml` und den
Hauptschlüssel `/etc/tuplekit/master.key`. Den Schlüssel kann nur root lesen;
systemd reicht ihn dem Dienst als Credential durch.

1. `/etc/tuplekit/config.toml` anpassen: `public_url` auf die Adresse setzen,
   die im Browser aufgerufen wird, und die Datenbankserver unter
   `connections.allowed_hosts` eintragen. Alle Einstellungen erklärt
   [configuration.md](configuration.md) (englisch).
2. Den Dienst starten und das einmalige Einrichtungs-Token aus dem Log lesen:

   ```sh
   sudo systemctl enable --now tuplekit
   sudo journalctl -u tuplekit | grep setup_token
   ```

3. Den Reverse Proxy einrichten (siehe unten), die öffentliche Adresse öffnen
   und mit dem Token das erste Konto anlegen. Es wird Owner und muss sofort
   einen Passkey oder eine Authenticator-App einrichten.
4. Die Installation prüfen:

   ```sh
   sudo tuplekit doctor
   ```

`/etc/tuplekit/master.key` getrennt von `/var/lib/tuplekit` sichern. Eine
Sicherung, die beides enthält, ist so gut wie eine unverschlüsselte, und ohne
den Schlüssel sind die gespeicherten Datenbank-Passwörter verloren.

Für spätere Backups der verwalteten Datenbanken die Client-Programme
installieren: `postgresql-client` (für aktuelle Versionen aus dem
PGDG-Repository) und `mariadb-client`.

## Docker

Das Image `ghcr.io/musiker15/tuplekit` läuft ohne root und mit
schreibgeschütztem Dateisystem. Es bringt `pg_dump` für PostgreSQL 17 bis 19
und `mariadb-dump` mit.

```sh
mkdir tuplekit && cd tuplekit
curl -fsSLO https://raw.githubusercontent.com/Musiker15/tuplekit/main/deploy/docker/compose.yaml
curl -fsSL -o config.toml https://raw.githubusercontent.com/Musiker15/tuplekit/main/deploy/config.toml
head -c 32 /dev/urandom | base64 > master.key
sudo chown 10001:10001 master.key && sudo chmod 600 master.key
# public_url und connections.allowed_hosts in config.toml eintragen
docker compose up -d
docker compose logs tuplekit | grep setup_token
```

Der Container gibt Port 8080 nur auf `127.0.0.1` frei. Der Reverse Proxy
zeigt dorthin.

## Reverse Proxy

Das Paket legt Beispiele unter `/usr/share/doc/tuplekit/examples/` ab; dieselben
Dateien liegen im Repository unter [deploy/](../deploy/):

| Aufbau | Apache2 | nginx |
| --- | --- | --- |
| Eigener Hostname (`https://db.example.com`) | `apache2/tuplekit-subdomain.conf` | `nginx/tuplekit-subdomain.conf` |
| Unterpfad (`https://example.com/db`) | `apache2/tuplekit-subpath.conf` | `nginx/tuplekit-subpath.conf` |

Die Beispiele geben die Client-Adresse weiter, schalten die Pufferung für
Server-Sent Events ab und erlauben Uploads bis 1 GiB. Unter einem Unterpfad
reicht der Proxy den Pfad unverändert durch; `public_url` muss denselben Pfad
enthalten.

Tuplekit setzt seine Sicherheitsheader selbst (Content Security Policy, HSTS,
`X-Frame-Options`). Im Proxy dürfen sie nicht ein zweites Mal gesetzt werden.
Setzt Apache2 sie global, für diesen Host mit `Header always unset` entfernen.

Apache2 braucht `a2enmod ssl proxy proxy_http headers`.

Für einen Unix-Socket statt TCP `listen = "unix:/run/tuplekit/tuplekit.sock"`
setzen, den Benutzer des Webservers in die Gruppe `tuplekit` aufnehmen und die
auskommentierten Socket-Zeilen der Beispiele verwenden.

Die CI startet das Docker-Image hinter jedem Beispiel und installiert das
`.deb` auf Debian 13 hinter Apache2 und nginx. Die Beispiele sind also
getestet.

## Updates

Das neue Paket installieren oder das neue Image ziehen. Beim Start migriert
Tuplekit seine interne Datenbank und legt vorher eine Kopie daneben
(`tuplekit.db.before-migration-<Zeit>`).

## Tuplekit entfernen

`sudo apt remove tuplekit` behält Daten, Konfiguration und Hauptschlüssel.
`sudo apt purge tuplekit` löscht auch diese.
