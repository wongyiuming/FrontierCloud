"""Lightweight policy contracts; real Gin/Nginx/Chromium run on the dev host."""
import base64
import hashlib
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]


class BrowserSecurityContractTests(unittest.TestCase):
    def test_account_base_does_not_redirect_to_a_different_route(self):
        config = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        for selector in ('= /api/v1/karaoke/account', '^~ /api/v1/karaoke/account/'):
            rule = 'location ' + selector + ' {'
            self.assertEqual(config.count(rule), 1, selector)
            location = config.split(rule, 1)[1].split('}', 1)[0].strip()
            self.assertEqual(location, 'include /etc/nginx/account-proxy.conf;')
        policy = (ROOT / 'nginx/account-proxy.conf').read_text(encoding='utf-8')
        self.assertIn('proxy_pass http://frontiercloud_web;', policy)
        self.assertIn('proxy_next_upstream off;', policy)
        self.assertIn('proxy_set_header X-Forwarded-Proto $scheme;', policy)
        self.assertIn('include /etc/nginx/karaoke-security-headers.conf;', policy)
        self.assertIn('add_header Cache-Control "private, no-store" always;', policy)
        self.assertIn('location ^~ /api/v1/karaoke/account/recordings {', config)

    def test_retirement_timeout_is_scoped_to_authenticated_admin_routes(self):
        config = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        rule = 'location ~ "^/api/v1/media/admin/nodes/[a-f0-9]{32}/retire/(check|apply)$" {'
        retirement = config.split(rule, 1)[1].split('\n        }', 1)[0]
        self.assertIn('proxy_read_timeout 365d;', retirement)
        self.assertIn('proxy_send_timeout 300s;', retirement)
        self.assertIn('proxy_set_header X-Forwarded-Proto $scheme;', retirement)
        ordinary = config.split('        location / {', 2)[-1].split('\n        }', 1)[0]
        self.assertIn('proxy_read_timeout 300s;', ordinary)

    def test_media_internal_alias_preserves_authorized_cors_and_cache_headers(self):
        config = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        extra = (ROOT / 'nginx/transport/https/extra-servers.conf').read_text(encoding='utf-8')
        dockerfile = (ROOT / 'nginx/Dockerfile').read_text(encoding='utf-8')
        for server in (config, extra):
            self.assertIn('include /etc/nginx/internal-media.conf;', server)
        self.assertIn('COPY nginx/internal-media.conf /etc/nginx/internal-media.conf', dockerfile)
        media = (ROOT / 'nginx/internal-media.conf').read_text(encoding='utf-8')
        section = media.split('location ^~ /_protected_media/ {', 1)[1].split('\n}', 1)[0]
        for directive in ('internal;', 'alias /app/data/media/;',
                          'add_header Cache-Control $upstream_http_cache_control always;',
                          'add_header Access-Control-Allow-Origin $upstream_http_access_control_allow_origin always;',
                          'add_header Access-Control-Expose-Headers $upstream_http_access_control_expose_headers always;',
                          'add_header Vary $upstream_http_vary always;',
                          'include /etc/nginx/security-headers.conf;'):
            self.assertIn(directive, section)
        self.assertNotIn('types { }', section)
        self.assertNotIn('default_type application/octet-stream;', section)

    def test_placement_ids_are_only_returned_on_signed_direct_redirects(self):
        config = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        extra = (ROOT / 'nginx/transport/https/extra-servers.conf').read_text(encoding='utf-8')
        filtering = (ROOT / 'nginx/proxy-response-headers.conf').read_text(encoding='utf-8')
        for kind in ('resource', 'object'):
            header = f'X-Media-{kind.title()}-ID'
            self.assertIn(f'proxy_hide_header {header};', filtering)
            rule = config.split(f'map $status $direct_{kind}_id {{', 1)[1].split('}', 1)[0]
            self.assertEqual(rule.split(), ['307', f'$media_{kind}_id;', 'default', '"";'])
            for server in (config, extra):
                signed = server.split('location ^~ /_fc_public_proxy/ {', 1)[1].split('location ', 1)[0]
                self.assertIn(f'add_header {header} $direct_{kind}_id always;', signed)
                self.assertEqual(server.count(f'add_header {header} '), 1)
                self.assertNotIn('add_header X-Media-Owner-ID', server)
                self.assertNotIn('proxy_pass_header X-Media-', server)

    def test_internal_relays_forward_only_read_headers_and_their_own_capability(self):
        media = (ROOT / 'nginx/internal-media.conf').read_text(encoding='utf-8')
        for kind in ('media', 'recording'):
            block = media.split(f'location ~ "^/_relay_{kind}/', 1)[1].split('\n}', 1)[0]
            self.assertIn('proxy_pass_request_headers off;', block)
            self.assertIn('proxy_pass_request_body off;', block)
            expected = {
                'Host': '$relay_host:$relay_port',
                'Connection': '""',
                'Content-Length': '""',
                'X-Request-ID': '$request_id',
                f'X-{kind.title()}-Capability': '$relay_token',
                'Range': '$http_range',
                'If-Range': '$http_if_range',
                'If-None-Match': '$http_if_none_match',
                'If-Modified-Since': '$http_if_modified_since',
            }
            if kind == 'media':
                expected['Traceparent'] = '$forwarded_traceparent'
                expected['Accept'] = '$http_accept'
            declared = re.findall(r'proxy_set_header\s+(\S+)\s+([^;]+);', block)
            self.assertCountEqual(declared, expected.items(), kind)

    def test_edge_serves_versioned_player_scripts(self):
        config = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        for name in ('player.js', 'media-browser.js', 'lyrics.js'):
            route = config.split(f'location = /static/js/{name}', 1)[1].split('}', 1)[0]
            self.assertIn(f'alias /app/static/js/{name};', route)
            self.assertIn('Cache-Control $versioned_static_cache_control', route)
            self.assertNotIn('serviceWorker', (ROOT / 'static/js' / name).read_text(encoding='utf-8'))

    def test_fixed_maintenance_inline_code_matches_csp_hashes(self):
        page = (ROOT / 'nginx/maintenance.html').read_text(encoding='utf-8')
        config = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        for _, body in re.findall(r'<(style|script)>(.*?)</\1>', page, re.S):
            digest = base64.b64encode(hashlib.sha256(body.encode()).digest()).decode()
            self.assertIn(f"'sha256-{digest}'", config)
        gate = (ROOT / 'nginx/maintenance-gate.conf').read_text(encoding='utf-8')
        self.assertIn('include /etc/nginx/security-headers.conf;', gate)
        self.assertIn('if (-f /app/data/.frontiercloud-maintenance)', gate)
        self.assertIn('if (-e /app/data/.frontiercloud-native-maintenance)', gate)
        self.assertNotIn('/run/frontiercloud-maintenance/enabled', gate)
        self.assertNotIn('if (-f /app/data/.frontiercloud-force-open)', gate)
        self.assertIn('/__maintenance.html $edge_csp;', config)

    def test_tls_default_server_uses_the_same_modern_policy(self):
        policy = (ROOT / 'nginx/transport/https/tls-policy.conf').read_text(encoding='utf-8')
        self.assertIn('ssl_protocols TLSv1.2 TLSv1.3;', policy)
        self.assertIn('http2 on;', policy)
        self.assertIn('ssl_session_tickets off;', policy)
        self.assertNotIn('HIGH:', policy)
        for name in ('public-tls.conf', 'extra-servers.conf'):
            self.assertIn('include /etc/nginx/transport/https/tls-policy.conf;',
                          (ROOT / 'nginx/transport/https' / name).read_text(encoding='utf-8'))

    def test_player_has_no_inline_event_handler_or_eval(self):
        for page in (ROOT / 'static/media').glob('*.html'):
            self.assertNotRegex(page.read_text(encoding='utf-8'), r'\bon(?:click|error|load)\s*=')
        player = (ROOT / 'static/js/player.js').read_text(encoding='utf-8')
        self.assertNotIn('onclick=', player)
        self.assertIn("listContainer.addEventListener('click'", player)
        self.assertNotRegex(player, r'\beval\(|new Function\(')

    def test_edge_preserves_nonce_policy_without_duplicate_headers(self):
        config = (ROOT / 'nginx/nginx.conf').read_text(encoding='utf-8')
        self.assertIn('server_tokens off;', config)
        filtering = (ROOT / 'nginx/proxy-response-headers.conf').read_text(encoding='utf-8')
        self.assertIn('proxy_hide_header Content-Security-Policy;', filtering)
        media = (ROOT / 'nginx/internal-media.conf').read_text(encoding='utf-8')
        self.assertEqual((config + media).count('include /etc/nginx/proxy-response-headers.conf;'), 4)
        # Each locally declared hide list replaces, rather than merges with,
        # the parent list; cover both relays and the karaoke cache override.
        for location in re.findall(r'location [^\n]*\{(.*?)\n\s*}', config + media, re.S):
            if 'proxy_hide_header ' in location:
                self.assertIn('include /etc/nginx/proxy-response-headers.conf;', location)
        recording = media.split('(?<relay_recording>', 1)[1].split('\n}', 1)[0]
        self.assertIn('proxy_ignore_headers X-Accel-Redirect;', recording)
        canonical = config.split('location = /api/v1/media/admin {', 1)[1].split('\n        }', 1)[0]
        self.assertIn('absolute_redirect off;', canonical)
        self.assertIn('return 308 /api/v1/media/admin/$is_args$args;', canonical)
        karaoke = config.split('location = /karaoke/ {', 1)[1].split('\n        }', 1)[0]
        self.assertIn('add_header Cache-Control "private, no-store" always;', karaoke)
        for name in ('security-headers.conf', 'karaoke-security-headers.conf'):
            headers = (ROOT / 'nginx' / name).read_text(encoding='utf-8')
            self.assertIn('add_header Content-Security-Policy $frontiercloud_csp always;', headers)

    def test_browser_waits_do_not_require_unsafe_eval(self):
        driver = (ROOT / 'tests/browser_security_smoke.py').read_text(encoding='utf-8')
        expressions = re.findall(r'wait_for_function\(([^\n]+)', driver)
        self.assertEqual(len(expressions), 3)
        for expression in expressions:
            self.assertIn('=>', expression)


if __name__ == '__main__':
    unittest.main()
