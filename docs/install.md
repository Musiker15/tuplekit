# Installing Tuplekit

Tuplekit runs on Debian 13, either from the `.deb` package with systemd or as
a Docker container. In both cases a reverse proxy (Apache2 or nginx) sits in
front and handles TLS; Tuplekit itself only listens on `127.0.0.1` or a Unix
socket.

[Deutsche Fassung](install.de.md)

> The `.deb` packages, archives and checksums of every version are on the
> [releases page](https://github.com/Musiker15/tuplekit/releases); the image is
> `ghcr.io/musiker15/tuplekit`.

## Before you start

- A host name with a TLS certificate, for example `db.example.com`, or a sub
  path of an existing site, for example `https://example.com/db`.
- Apache2 or nginx on the same machine.
- The database servers Tuplekit should reach. They go on an allow list.

## Native installation with the .deb package

```sh
sudo apt install ./tuplekit_<version>_amd64.deb
```

The package creates the system user `tuplekit`, the data directory
`/var/lib/tuplekit`, the configuration `/etc/tuplekit/config.toml` and the
master key `/etc/tuplekit/master.key`. Only root can read the key; systemd
hands it to the service as a credential.

1. Edit `/etc/tuplekit/config.toml`: set `public_url` to the address users
   will open, and list your database servers under
   `connections.allowed_hosts`. [configuration.md](configuration.md) explains
   every setting.
2. Start the service and read the one-time setup token from the log:

   ```sh
   sudo systemctl enable --now tuplekit
   sudo journalctl -u tuplekit | grep setup_token
   ```

3. Set up the reverse proxy (see below), open the public URL and create the
   first account with the token. It becomes the owner and has to add a passkey
   or an authenticator app right away.
4. Check the installation:

   ```sh
   sudo tuplekit doctor
   ```

Back up `/etc/tuplekit/master.key` separately from `/var/lib/tuplekit`. A
backup that holds both is as good as an unencrypted one, and without the key
the stored database passwords are lost.

For backups of the managed databases, install the client tools:
`postgresql-client-<version>` from the PGDG repository and `mariadb-client`.
`pg_dump` has to be at least as new as the newest PostgreSQL server you
back up; Tuplekit uses the newest version under `/usr/lib/postgresql`.
The backup files go to `/var/lib/tuplekit/backups`, encrypted; reading them
needs the master key, so keep that key when you move the data directory.

## Docker

The image `ghcr.io/musiker15/tuplekit` runs without root and with a read-only
file system. It includes `pg_dump` for PostgreSQL 17 to 19 and
`mariadb-dump`.

```sh
mkdir tuplekit && cd tuplekit
curl -fsSLO https://raw.githubusercontent.com/Musiker15/tuplekit/main/deploy/docker/compose.yaml
curl -fsSL -o config.toml https://raw.githubusercontent.com/Musiker15/tuplekit/main/deploy/config.toml
head -c 32 /dev/urandom | base64 > master.key
sudo chown 10001:10001 master.key && sudo chmod 600 master.key
# set public_url and connections.allowed_hosts in config.toml
docker compose up -d
docker compose logs tuplekit | grep setup_token
```

The container publishes port 8080 on `127.0.0.1` only. Point the reverse
proxy there.

## Reverse proxy

The package installs examples to `/usr/share/doc/tuplekit/examples/`; the same
files are in [deploy/](../deploy/) in the repository:

| Setup | Apache2 | nginx |
| --- | --- | --- |
| Own host name (`https://db.example.com`) | `apache2/tuplekit-subdomain.conf` | `nginx/tuplekit-subdomain.conf` |
| Sub path (`https://example.com/db`) | `apache2/tuplekit-subpath.conf` | `nginx/tuplekit-subpath.conf` |

The examples forward the client address, turn off buffering for Server-Sent
Events and allow uploads up to 1 GiB. Under a sub path, the proxy passes the
path unchanged; `public_url` must contain the same path.

Tuplekit sends its own security headers (Content Security Policy, HSTS,
`X-Frame-Options`). Do not set them in the proxy a second time. If your Apache2
sets them globally, remove them for this host with `Header always unset`.

Apache2 needs `a2enmod ssl proxy proxy_http headers`.

To use a Unix socket instead of TCP, set
`listen = "unix:/run/tuplekit/tuplekit.sock"`, add the web server user to the
group `tuplekit` and use the socket lines that are commented out in the
examples.

The CI starts the Docker image behind every example and installs the `.deb` on
Debian 13 behind Apache2 and nginx, so the examples are tested.

## Updates

Install the new package or pull the new image. On start, Tuplekit migrates its
internal database and writes a copy of it next to the original first
(`tuplekit.db.before-migration-<time>`).

## Removing Tuplekit

`sudo apt remove tuplekit` keeps the data, the configuration and the master
key. `sudo apt purge tuplekit` deletes them too.
