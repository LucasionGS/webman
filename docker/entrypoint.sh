#!/bin/bash
# Start nginx, MariaDB and PHP-FPM as root, then run the given command as "tester".
nginx
service mariadb start > /dev/null 2>&1
service "$(ls /etc/init.d | grep -m1 php.*fpm)" start > /dev/null 2>&1
P="/opt/webman/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
if [[ "$WEBMAN_AS_ROOT" == "1" ]]; then
  exec bash -lc "export PATH=$P; $*"
fi
exec sudo -u tester -H bash -lc "export PATH=$P; $*"
