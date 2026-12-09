#!/bin/bash
##################################################
# webman end-to-end test (runs inside the container)
##################################################
# Usage: docker/run.sh "$(cat docker/e2e.sh)"
# Drives the real binary through the main flows as a sudo-capable user and
# fails on the first unexpected result. Each check prints one line.

FAILED=0

# Print a pass/fail line for a check and remember failures
check() {
  local NAME="$1"
  shift
  if "$@" > /tmp/e2e.out 2>&1; then
    printf "\033[32mok\033[0m    %s\n" "$NAME"
  else
    printf "\033[31mFAIL\033[0m  %s\n" "$NAME"
    sed 's/^/      /' /tmp/e2e.out | tail -n 15
    FAILED=1
  fi
}

# Run a command and require a specific exit code
expect_exit() {
  local CODE="$1"
  shift
  "$@"
  [[ $? -eq "$CODE" ]]
}

# Fetch a site through the local nginx and print the status code
status_of() {
  sleep 1 # reloads are graceful, give the new workers a moment
  curl -s -o /dev/null -w "%{http_code}" -H "Host: $1" "http://127.0.0.1${2:-/}"
}
export -f status_of

sudo mariadb -e "CREATE USER IF NOT EXISTS tester@localhost IDENTIFIED VIA unix_socket; GRANT ALL ON *.* TO tester@localhost WITH GRANT OPTION"

# Setup
check "analyze -j is valid JSON" bash -c 'webman analyze -j | python3 -m json.tool > /dev/null'
check "init -y writes the config" webman init -y
check "version" webman version

# Sites and templates
check "template list includes built-ins" bash -c 'webman template list | grep -q "php .*builtin"'
check "site create (vhost only)" webman site create a.test --enable
check "a.test is served" bash -c '[[ "$(status_of a.test)" == "404" ]]'
check "site create -t php --init" webman site create b.test -t php --init --enable
check "b.test runs PHP" bash -c 'sleep 1; curl -s -H "Host: b.test" http://127.0.0.1/ | grep -q "PHP Version"'
check "site disable" webman site disable b.test -y
check "site list shows b.test disabled" bash -c 'webman site list -j | python3 -c "import json,sys; s={x[\"name\"]:x for x in json.load(sys.stdin)}; sys.exit(0 if not s[\"b.test\"][\"enabled\"] else 1)"'
check "site enable" webman site enable b.test

# Safe edits
cp /etc/nginx/sites-available/a.test /tmp/a.orig
check "broken write exits 3" expect_exit 3 webman api site.write '{"site":"a.test","content":"server { bogus_directive on; }\n"}' -y
check "broken write was restored byte for byte" cmp /tmp/a.orig /etc/nginx/sites-available/a.test
check "nginx config still valid" sudo nginx -t -q
check "history lists the restore" bash -c 'webman history | grep -q restored'
check "rollback the last change" webman rollback -y

# Logs
for i in $(seq 1 20); do curl -s -o /dev/null -H "Host: a.test" "http://127.0.0.1/missing$i"; done
check "log -n 5 --status 4xx" bash -c '[[ "$(webman log a.test -n 5 --status 4xx | wc -l)" -ge 5 ]]'
check "log stats -j" bash -c 'webman log stats a.test -j | python3 -c "import json,sys; sys.exit(0 if json.load(sys.stdin)[\"total\"] >= 20 else 1)"'

# Database
check "db create" webman db create e2e_db -y
check "db query creates a table" webman db query e2e_db "CREATE TABLE t (id INT PRIMARY KEY, v VARCHAR(20))" -y
check "db row insert" webman db row insert e2e_db t --set id=1 --set v=one -y
check "db row update" webman db row update e2e_db t --key id=1 --set v=uno -y
check "db rows shows the update" bash -c 'webman db rows e2e_db t -j | grep -q uno'
check "db dump" webman db dump e2e_db -o /tmp/e2e.sql
check "db drop" webman db drop e2e_db -y

# Removal
check "site remove keeps the web root by default" bash -c 'webman site remove b.test -y && [[ -d /var/www/b.test ]]'
check "missing argument exits 2" expect_exit 2 webman site remove

exit "$FAILED"
