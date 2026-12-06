# SPDX-License-Identifier: AGPL-3.0-only
# Apache2 from Debian 13 for the reverse proxy tests.
FROM debian:13-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends apache2 \
 && rm -rf /var/lib/apt/lists/* \
 && a2enmod -q ssl proxy proxy_http headers \
 && a2dissite -q 000-default
CMD ["apachectl", "-D", "FOREGROUND"]
