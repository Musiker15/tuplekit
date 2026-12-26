# SPDX-License-Identifier: AGPL-3.0-only
# Apache2 from Debian 13 for the reverse proxy tests.
FROM debian:13-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979
RUN apt-get update \
 && apt-get install -y --no-install-recommends apache2 \
 && rm -rf /var/lib/apt/lists/* \
 && a2enmod -q ssl proxy proxy_http headers \
 && a2dissite -q 000-default
CMD ["apachectl", "-D", "FOREGROUND"]
