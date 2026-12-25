#!/bin/sh
set -eu

tls_enabled=$(printf '%s' "${TLS_ENABLED:-false}" | tr '[:upper:]' '[:lower:]')
public_bind_address=${PUBLIC_BIND_ADDRESS:-0.0.0.0}
master_public_ipv6=${MASTER_PUBLIC_IPV6:-false}
master_ipv6_bind=${MASTER_PUBLIC_IPV6_BIND_ADDRESS:-}

case "$tls_enabled" in
  true|1|yes|on) nginx_mode=https ;;
  false|0|no|off) nginx_mode=http ;;
  *)
    echo "TLS_ENABLED must be a boolean for nginx" >&2
    exit 1
    ;;
esac

case "$public_bind_address" in
  0.0.0.0) ipv6_enabled=false ;;
  ::) ipv6_enabled=true ;;
  *)
    echo "PUBLIC_BIND_ADDRESS must be 0.0.0.0 or :: for nginx" >&2
    exit 1
    ;;
esac

case "$master_public_ipv6/$master_ipv6_bind" in
  false/) ;;
  true/::)
    if [ "$public_bind_address" != 0.0.0.0 ]; then
      echo "Master dual-stack requires PUBLIC_BIND_ADDRESS=0.0.0.0" >&2
      exit 1
    fi
    ipv6_enabled=true
    ;;
  *)
    echo "Master dual-stack requires MASTER_PUBLIC_IPV6=true and MASTER_PUBLIC_IPV6_BIND_ADDRESS=:: together" >&2
    exit 1
    ;;
esac

source_dir="/etc/nginx/transport/$nginx_mode"
template_dir=/etc/nginx/templates/runtime

install -d -m 0755 "$template_dir"
for config_name in extra-servers.conf public-listen.conf public-tls.conf; do
  install -m 0644 "$source_dir/$config_name" "$template_dir/$config_name.template"
  if [ "$ipv6_enabled" = true ]; then
    sed -i 's/^\([[:space:]]*\)# IPV6 /\1/' "$template_dir/$config_name.template"
  fi
done

# Compose supplies only the export switch. Restore the disabled template on
# restart even if a previous run selected the optional local syslog writer.
if [ "${EDGE_LOG_EXPORT:-}" = 1 ]; then
  sed -i 's/^    # access_log syslog:/    access_log syslog:/' /etc/nginx/templates/nginx.conf.template
else
  sed -i 's/^    access_log syslog:/    # access_log syslog:/' /etc/nginx/templates/nginx.conf.template
fi

# SERVER_NAME stays a bare certificate identity. Nginx compares bracketed IPv6
# HTTP Host literals; change only this fixed placeholder, never interpolate an
# unvalidated environment value into a sed program. Repeated starts are stable.
for template in /etc/nginx/templates/nginx.conf.template "$template_dir/extra-servers.conf.template"; do
  sed -i 's/server_name \[${SERVER_NAME}\];/server_name ${SERVER_NAME};/g' "$template"
  case "${SERVER_NAME:-localhost}" in
    *:*) sed -i 's/server_name ${SERVER_NAME};/server_name [${SERVER_NAME}];/g' "$template" ;;
  esac
done

echo "nginx: selected $nginx_mode configuration with PUBLIC_BIND_ADDRESS=$public_bind_address and IPv6 listener=$ipv6_enabled"
