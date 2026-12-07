# Glossary

Recurring terms in the interface, in English and German. Use exactly these
words in UI texts, error messages and documentation, so the same thing always
has the same name. Technical terms such as SQL keywords stay in English and
come after the plain wording: "Read (SELECT)", "Lesen (SELECT)".

German texts avoid addressing the user directly: "Tabelle löschen", not
"Lösche deine Tabelle".

| English | Deutsch | Notes |
| --- | --- | --- |
| audit log | Audit-Log | |
| backup | Backup | |
| column | Spalte | |
| connection | Verbindung | A saved database server with its settings |
| connection test | Verbindungstest | |
| credentials | Zugangsdaten | |
| database | Datenbank | |
| database server | Datenbankserver | |
| developer (role) | Developer (Rolle) | May change the structure |
| editor (role) | Editor (Rolle) | May change data |
| environment | Umgebung | Test or production |
| owner (role) | Owner (Rolle) | |
| passkey | Passkey | |
| password | Passwort | |
| permission | Recht | |
| production | Produktiv | Environment marker |
| recovery code | Wiederherstellungscode | |
| role | Rolle | |
| row | Zeile | |
| schema | Schema | |
| session | Sitzung | |
| sign in | anmelden | Not "log in" |
| sign out | abmelden | |
| single sign-on | Single Sign-on | Login through OIDC |
| statement | Statement | |
| table | Tabelle | |
| test (environment) | Test | Environment marker |
| two-factor authentication | Zwei-Faktor-Anmeldung | |
| user | Benutzer | |
| viewer (role) | Viewer (Rolle) | Read only |
| auditor (role) | Auditor (Rolle) | Reads the audit log only |
| admin (role) | Admin (Rolle) | |
| view | View | |
| materialized view | Materialized View | PostgreSQL |
| object tree | Objektbaum | |
| primary key | Primärschlüssel | |
| filter | Filter | |
| default value | Standardwert | |
| SQL editor | SQL-Editor | |
| table designer | Tabellen-Designer | |
| data type | Datentyp | |
| foreign key | Fremdschlüssel | |
| index | Index (Plural Indizes) | |
| constraint | Constraint | `UNIQUE` and `CHECK`; plain wording first, as in "Eindeutige Werte (UNIQUE)" |
| query (saved) | Abfrage | A named statement in the SQL editor |
| history | Verlauf | Statements run in the SQL editor |
| roll back | zurückrollen | |
| dry run | Nur testen (zurückrollen) | Runs a statement and rolls it back |
| database user | Datenbank-Benutzer | An account on the database server, not in Tuplekit; also the name of the page |
| database role | Rolle | A database account that cannot sign in and passes its privileges on; say "Datenbank-Rolle" where it could be mistaken for a Tuplekit role |
| account (database) | Konto | User or role on the database server |
| privilege | Recht | What `GRANT` gives; plain wording first, then the SQL name |
| grant option | Weitergaberecht | `WITH GRANT OPTION` |
| admin option | Admin-Option | `WITH ADMIN OPTION` on a role membership |
| member of (a role) | Mitglied von | |
| database session | Datenbanksitzung | A connection to the database server; "Sitzung" alone is a Tuplekit sign-in |
| lock | Sperre | |
| blocked by | blockiert von | A session waiting for another one's lock |
| server overview | Serverübersicht | |
| function | Funktion | |
| procedure | Prozedur | |
| trigger | Trigger | |
| sequence | Sequenz | |
| type (data type object) | Typ | PostgreSQL `CREATE TYPE` |
| domain | Domain | PostgreSQL |
| event | Event | MariaDB, a scheduled statement |
| restart (a sequence) | neu starten | Sets the value a sequence returns next |
| refresh (a materialized view) | aktualisieren | Runs its query again |
| query plan | Abfrageplan | The result of `EXPLAIN` |
| run and measure | ausführen und messen | `EXPLAIN ANALYZE` |
| backup | Backup | A logical dump of one database |
| restore | wiederherstellen, Wiederherstellung | |
| restore test | Test der Wiederherstellung | Restores into a temporary database |
| schedule (backups) | Zeitplan | |
| maintenance | Wartung | VACUUM, ANALYZE, REINDEX, OPTIMIZE, CHECK, REPAIR |
| setting (server) | Einstellung | A PostgreSQL parameter or MariaDB system variable |
| configuration (server) | Konfiguration | The page with the server's settings; "Serverkonfiguration" as its title |
| reset to default | auf Standard zurücksetzen | |
| restart (server) | Neustart | |
| extension | Extension | PostgreSQL `CREATE EXTENSION` |
| install (an extension) | installieren | |
| update (an extension) | aktualisieren | To another version |
| remove (an extension) | entfernen | `DROP EXTENSION` |
| partition | Partition | PostgreSQL |
| partition key | Partitionsschlüssel | Shown as "Partitioniert nach" |
| bound (of a partition) | Grenze | `FOR VALUES ...` or `DEFAULT` |
| refresh without locking | ohne Sperre aktualisieren | `REFRESH ... CONCURRENTLY` |
| switch on / switch off (an event) | einschalten / ausschalten | |
| row-level security | Zeilensicherheit | PostgreSQL RLS |
| policy (row-level security) | Richtlinie | `CREATE POLICY` |
| permissive / restrictive (policy) | erlaubend / einschränkend | Combined with OR / AND |
| hold the owner to it | auch für den Eigentümer | `FORCE ROW LEVEL SECURITY` |
| default privileges | Standardrechte | `ALTER DEFAULT PRIVILEGES` |
| client authentication | Anmeldung am Server | `pg_hba.conf` |
| storage engine | Storage Engine | MariaDB |
| definition | Definition | The statement that creates an object |
| definition editor | Definitions-Editor | Forms for PostgreSQL functions, procedures and triggers |
| powerful (right) | weitreichend | Rights over the whole server or other accounts; need the account name as confirmation |
