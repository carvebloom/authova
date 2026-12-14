#!/usr/bin/env python3
"""Opt-in real HTTP driver. No DB/lifecycle operations, tokens or cookie output.
Uses the existing Go demo RP (go-oidc/oauth2), never a custom JWT verifier.
"""
import argparse
from contextlib import contextmanager
import signal
import sys
import base64
import hashlib
import hmac
from html.parser import HTMLParser
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import socket
import struct
import subprocess
import time
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
STATE = ROOT / '.local-test/real-login-v1'
CORE, CONSOLE, MAIL, RP = ['http://127.0.0.1:' + str(p) for p in (43200, 43201, 43202, 43203)]
os.umask(0o077)


class GateFailure(Exception):
    pass


def require(value, label):
    if not value:
        raise GateFailure(label)


class Budget:
    """One host-monotonic interval supplied by capture, never renewed by a child."""
    def __init__(self, issued_ns, deadline_ns, domain):
        now = time.monotonic_ns()
        require(domain == 'host-monotonic', 'wrong_clock_domain')
        require(0 < issued_ns <= now < deadline_ns and deadline_ns - issued_ns <= 300_000_000_000,
                'invalid_original_interval')
        self.issued_ns, self.deadline_ns = issued_ns, deadline_ns
        self.domain, self.phases = domain, []
        require(self.remaining() > 0, 'insufficient_cleanup_reserve')

    def remaining(self, cleanup=False):
        # Work stops 12s early: TERM5 + KILL/Wait3 + final record4.
        reserve = 4 if cleanup else 12
        return max(0, (self.deadline_ns - time.monotonic_ns()) / 1e9 - reserve)

    def timeout(self, maximum=20, cleanup=False):
        remaining = self.remaining(cleanup)
        require(remaining > 0, 'original_deadline_exhausted')
        return min(maximum, remaining)

    def sleep(self, seconds):
        with self.phase('wait'):
            self._sleep(seconds)

    def _sleep(self, seconds):
        require(0 <= seconds < self.remaining(), 'wait_exceeds_original_deadline')
        time.sleep(seconds)
        self.timeout()

    @contextmanager
    def phase(self, name):
        item = dict(phase=name, started_ns=time.monotonic_ns(), status='UNKNOWN')
        self.phases.append(item)
        try:
            self.timeout()
            yield
            self.timeout()
            item['status'] = 'completed'
        except BaseException:
            item['status'] = 'failed'
            raise
        finally:
            item['ended_ns'] = time.monotonic_ns()

    def alarm(self, cleanup=False):
        # POSIX main-thread absolute interruption also bounds slow headers/bodies.
        signal.setitimer(signal.ITIMER_REAL, self.timeout(300, cleanup))


def expired(signum, frame):
    raise GateFailure('original_deadline_exhausted')


def rp_environment(config):
    # No parent env reads, including proxy/provider/token/SSL inputs.
    return {'PATH': '/usr/bin:/bin', 'HOME': str(config.parent), 'TMPDIR': str(config.parent),
            'LANG': 'C', 'AUTHOVA_DEMO_CONFIG': str(config)}


def cleanup_rp(process, budget):
    if process is None:
        return {'state': 'not_started'}
    result = {'state': 'UNKNOWN', 'term': False, 'kill': False, 'wait': False, 'started_ns': time.monotonic_ns()}
    try:
        if process.poll() is None:
            try:
                process.terminate()
                result['term'] = True
            except ProcessLookupError:
                pass
        try:
            code = process.wait(timeout=budget.timeout(5, cleanup=True))
        except subprocess.TimeoutExpired:
            process.kill()
            result['kill'] = True
            code = process.wait(timeout=budget.timeout(3, cleanup=True))
        result['wait'] = True
        result['returncode'] = code
        if budget.remaining(cleanup=True) > 0:
            result['state'] = 'reaped_in_time'
    except BaseException:
        # An interrupted/missing Wait still requires an owned-handle kill attempt.
        # No third Wait or deadline extension; the outer capture owns UNKNOWN.
        if not result['kill']:
            try:
                process.kill()
                result['kill'] = True
            except OSError:
                pass
    result['ended_ns'] = time.monotonic_ns()
    return result


class Fields(HTMLParser):
    def __init__(self, text):
        super().__init__()
        self.inputs, self.actions, self.dd = {}, [], []
        self.in_dd = False
        self.feed(text)

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == 'input':
            self.inputs[a.get('name')] = a.get('value', '')
        if tag == 'form':
            self.actions.append(a.get('action', ''))
        if tag == 'dd':
            self.in_dd = True
            self.dd.append('')

    def handle_endtag(self, tag):
        if tag == 'dd':
            self.in_dd = False

    def handle_data(self, data):
        if self.in_dd:
            self.dd[-1] += data


def allowed_url(raw):
    u = urllib.parse.urlsplit(raw)
    return (u.scheme + '://' + u.netloc in (CORE, CONSOLE, MAIL, RP)
            and u.username is None and u.password is None and not u.fragment)


class Redirects(urllib.request.HTTPRedirectHandler):
    def __init__(self, budget):
        self.budget = budget
        self.authorize = None
        self.callback = None

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        require(allowed_url(newurl), 'redirect_outside_fixture')
        req.timeout = self.budget.timeout()
        old = urllib.parse.urlsplit(req.full_url)
        new = urllib.parse.urlsplit(newurl)
        if (old.scheme, old.netloc) != (new.scheme, new.netloc):
            # Includes CookieJar's unredirected Cookie and explicitly supplied headers.
            sensitive = {'authorization', 'proxy-authorization', 'cookie', 'cookie2',
                         'x-csrf-token', 'idempotency-key'}
            # CookieJar adds unredirected Cookie for the source path. Let the jar
            # select destination cookies anew; never copy that source Cookie.
            require(not any(k.lower() in sensitive for k in req.headers) and
                    not any(k.lower() in sensitive - {'cookie', 'cookie2'} for k in req.unredirected_hdrs),
                    'sensitive_cross_origin_redirect')
        u = urllib.parse.urlsplit(newurl)
        if u.path.endswith('/authorize'):
            self.authorize = urllib.parse.parse_qs(u.query)
        if newurl.startswith(RP + '/apps/') and u.path.endswith('/callback'):
            self.callback = newurl
        redirected = super().redirect_request(req, fp, code, msg, headers, newurl)
        if redirected is not None and (old.scheme, old.netloc) != (new.scheme, new.netloc):
            for name in ('Cookie', 'Cookie2'):
                redirected.remove_header(name)
        return redirected


class Browser:
    def __init__(self, budget):
        self.budget = budget
        self.jar = http.cookiejar.CookieJar()
        self.redirect = Redirects(budget)
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(self.jar), self.redirect)

    def call(self, url, body=None, headers=None, expected=200):
        with self.budget.phase('http'):
            return self._call(url, body, headers, expected)

    def _call(self, url, body=None, headers=None, expected=200):
        require(allowed_url(url), 'request_outside_fixture')
        req = urllib.request.Request(url, data=body, headers=headers or {})
        try:
            response = self.opener.open(req, timeout=self.budget.timeout())
        except urllib.error.HTTPError as e:
            response = e
        with response:
            self.budget.timeout()
            raw = response.read(2 * 1024 * 1024 + 1)
            self.budget.timeout()
            require(len(raw) <= 2 * 1024 * 1024, 'body_limit')
            require(response.code == expected, 'http_status_' + str(response.code) + '_expected_' + str(expected))
            return raw.decode(), response.geturl()

    def json(self, url, body=None, token=None, origin=None, expected=200):
        headers = {'Content-Type': 'application/json'}
        if token:
            headers['Authorization'] = 'Bearer ' + token
            if body is not None:
                headers['Idempotency-Key'] = 'local-login-' + secrets.token_hex(12)
        if origin:
            headers['Origin'] = origin
        raw, _ = self.call(url, json.dumps(body).encode() if body is not None else None, headers, expected)
        return json.loads(raw) if raw else None

    def form(self, url, body, expected=200):
        return self.call(url, urllib.parse.urlencode(body).encode(),
                         {'Content-Type': 'application/x-www-form-urlencoded', 'Origin': CORE}, expected)


def save(path, data):
    # Never replace an attempt file, including the result after partial failure.
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
        f.flush()
        os.fsync(f.fileno())
    parent = os.open(path.parent, os.O_RDONLY)
    try:
        os.fsync(parent)
    finally:
        os.close(parent)


def totp(credentials):
    secret = credentials['totp_secret']
    key = base64.b32decode(secret + '=' * (-len(secret) % 8))
    digest = hmac.new(key, struct.pack('>Q', int(time.time()) // 30), hashlib.sha1).digest()
    offset = digest[-1] & 15
    return str((struct.unpack('>I', digest[offset:offset+4])[0] & 0x7fffffff) % 1000000).zfill(6)


def otp(email, budget):
    browser = Browser(budget)
    while budget.remaining() > 0:
        messages = browser.json(MAIL + '/api/v1/messages').get('messages', [])
        for message in messages:
            if not any(to.get('Address') == email for to in message.get('To', [])):
                continue
            detail = browser.json(MAIL + '/api/v1/message/' + message['ID'])
            import re
            codes = re.findall(r'(?<!\d)\d{6}(?!\d)', detail.get('Text', ''))
            require(len(set(codes)) == 1, 'mail_otp_ambiguous')
            return codes[0]
        budget.sleep(1)  # Read-only mail polling; no auth/write retry on 400 or 429.
    raise GateFailure('mail_delivery_timeout')


def flow(browser, key):
    text, url = browser.call(RP + '/apps/' + key + '/login')
    require(url.startswith(CORE + '/a/' + key + '/ui/flows/'), 'canonical_flow')
    q = browser.redirect.authorize or {}
    require(q.get('code_challenge_method') == ['S256'] and q.get('state') and q.get('nonce'), 'rp_pkce_state_nonce')
    require(Fields(text).inputs.get('_csrf'), 'flow_csrf')
    return text, url


def complete(browser, text, url):
    fields = Fields(text)
    require(url.replace(CORE, '') + '/complete' in fields.actions, 'consent_not_reached')
    text, home = browser.form(url + '/complete', {'_csrf': fields.inputs['_csrf']})
    require(home.startswith(RP + '/apps/') and home.endswith('/home'), 'rp_callback_session')
    fields = Fields(text)
    require(len(fields.dd) == 3 and fields.dd[0], 'verified_subject_missing')
    require(any(c.name.startswith('av_rp_session_') and c.has_nonstandard_attr('HttpOnly')
                and c.get_nonstandard_attr('SameSite') == 'Lax' for c in browser.jar), 'rp_cookie_flags')
    browser.call(browser.redirect.callback, expected=403)  # Consumed state cannot be replayed.
    return fields.dd[0]


def main(budget):
    checks, process = [], None
    result = dict(state='failed', checks=checks)
    signal.signal(signal.SIGALRM, expired)
    # Preserve every attempt, including failures, without raw HTTP/credentials.
    attempt = STATE / ('login-attempt-' + str(time.time_ns()))
    require((STATE / 'project-name').is_file(), 'initialize_owned_fixture_first')
    attempt.mkdir(mode=0o700)
    try:
        budget.alarm()
        with budget.phase('admission_platform_wait'):
            binary = STATE / 'bin/demo-rp'
            require(binary.is_file(), 'prepare_rp_in_heavy_window_first')
            # Fail before provisioning if the dedicated RP port belongs to another process.
            with socket.socket() as probe:
                probe.bind(('127.0.0.1', 43203))
            admin = json.loads((STATE / 'bootstrap/bootstrap.json').read_text())
            browser = Browser(budget)
            browser.call(CORE + '/readyz')
            browser.call(CONSOLE + '/healthz')
            browser.call(CONSOLE + '/')
            browser.call(CONSOLE + '/bff/me', expected=401)
            budget.sleep(31 - time.time() % 30)  # Wait before one attempt; never retry auth failures.
        with budget.phase('platform_console_auth'):
            login = dict(email=admin['Email'], password=admin['Password'], totp=totp(admin))
            token = browser.json(CORE + '/api/v1/platform/sessions', login, expected=201)['token']
            checks.append('platform_password_totp')
            budget.sleep(31 - time.time() % 30)
            login['totp'] = totp(admin)
            session = browser.json(CONSOLE + '/bff/login', login, origin=CONSOLE)
            browser.json(CONSOLE + '/bff/me')
            browser.json(CONSOLE + '/bff/logout', {}, origin=CONSOLE, expected=403)
            browser.call(CONSOLE + '/bff/logout', b'{}', {'Origin': CONSOLE,
                'Content-Type': 'application/json', 'X-CSRF-Token': session['csrf_token']}, expected=204)
            browser.call(CONSOLE + '/bff/me', expected=401)
            checks.append('console_password_totp_session_csrf_logout')
        with budget.phase('provision_new_app_client_identity'):
            app = browser.json(CORE + '/api/v1/apps', {'name': 'Independent real login',
                'slug': 'login-' + secrets.token_hex(6)}, token, expected=201)
            issuer = CORE + '/a/' + app['app_key']
            require(app['issuer'] == issuer, 'canonical_issuer')
            callback = RP + '/apps/' + app['app_key'] + '/callback'
            client = browser.json(CORE + '/api/v1/apps/' + app['id'] + '/clients',
                dict(name='Independent local RP', kind='confidential', redirect_uris=[callback],
                     allowed_scopes=['openid','profile','email'], allowed_audiences=['urn:authova:local-login'],
                     allowed_introspection_audiences=[], grant_types=['authorization_code']), token, expected=201)
            config = dict(origin=RP, console_url=CONSOLE, apps=[dict(name=app['name'], key=app['app_key'],
                issuer=issuer, client_id=client['client_id'], client_secret=client['client_secret'],
                scopes=['openid','profile','email'])])
            save(attempt / 'rp.json', config)
            credentials = dict(email='login-' + secrets.token_hex(8) + '@example.invalid', password=secrets.token_urlsafe(32))
            save(attempt / 'test-user.json', credentials)
        with budget.phase('rp_spawn_ready'):
            with (attempt / 'rp.log').open('xb') as log:
                process = subprocess.Popen([str(binary)], env=rp_environment(attempt / 'rp.json'),
                                           stdout=log, stderr=log)
            while True:
                require(process.poll() is None, 'rp_start_failed')
                try:
                    Browser(budget).call(RP + '/')
                    break
                except OSError:
                    budget.sleep(.2)
        with budget.phase('mail_registration_oidc_callback'):
            new = Browser(budget)
            page, url = flow(new, app['app_key'])
            new.form(url + '/challenges', dict(_csrf='wrong', purpose='register', channel='email', destination=credentials['email']), expected=403)
            page, _ = new.form(url + '/challenges', dict(_csrf=Fields(page).inputs['_csrf'], purpose='register', channel='email', destination=credentials['email']))
            fields = Fields(page)
            page, _ = new.form(url + '/verify', dict(_csrf=fields.inputs['_csrf'], challenge_id=fields.inputs['challenge_id'], code=otp(credentials['email'], budget)))
            page, _ = new.form(url + '/register', dict(_csrf=Fields(page).inputs['_csrf'], password=credentials['password'], display_name='Local login user'))
            subject = complete(new, page, url)
            checks.append('real_worker_mailpit_otp_registration_oidc_verified_callback')
        # Fresh browser: password must actually run instead of reusing the IdP session.
        with budget.phase('password_oidc_callback'):
            returning = Browser(budget)
            page, url = flow(returning, app['app_key'])
            page, _ = returning.form(url + '/password', dict(_csrf=Fields(page).inputs['_csrf'], kind='email', identifier=credentials['email'], password=credentials['password']))
            require(complete(returning, page, url) == subject, 'password_subject_changed')
            checks.append('real_password_pkce_oidc_stable_subject_and_callback_replay_rejected')
        result.update(state='finite_pass', scope='Real local HTTP protocol via existing Go RP; not browser/production TLS',
                      issuer=issuer, app_id=app['id'])
    except Exception as e:
        result.update(state='failed', failure=str(e) if isinstance(e, GateFailure) else 'driver_or_dependency_failure',
                      exception_type=type(e).__name__)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        try:
            budget.alarm(cleanup=True)
            result['cleanup'] = cleanup_rp(process, budget)
        except BaseException:
            result['cleanup'] = {'state': 'UNKNOWN', 'wait': False, 'kill': False}
            if process is not None:
                try:
                    process.kill()  # Owned positive handle only; never pretend this is a Wait.
                    result['cleanup']['kill'] = True
                except OSError:
                    pass
        finally:
            signal.setitimer(signal.ITIMER_REAL, 0)
        if result['cleanup']['state'] not in ('not_started', 'reaped_in_time'):
            result['work_state'] = result['state']
            result['state'] = 'unknown'
        result.update(clock_domain=budget.domain, issued_ns=budget.issued_ns,
                      deadline_ns=budget.deadline_ns, ended_ns=time.monotonic_ns(), phases=budget.phases)
        if time.monotonic_ns() >= budget.deadline_ns:
            result['state'] = 'unknown'
        save(attempt / 'result.json', result)
    print('Real local HTTP attempt: ' + result['state'] + '; private result: ' + str(attempt / 'result.json'))
    return 0 if result['state'] == 'finite_pass' else 1


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument('--issued-monotonic-ns', type=int, required=True)
    parser.add_argument('--deadline-monotonic-ns', type=int, required=True)
    parser.add_argument('--clock-domain', required=True, choices=['host-monotonic'])
    args = parser.parse_args()
    try:
        budget = Budget(args.issued_monotonic_ns, args.deadline_monotonic_ns, args.clock_domain)
        sys.exit(main(budget))
    except GateFailure:
        print('Real login refused: invalid/exhausted original interval or fixture admission.', file=sys.stderr)
        sys.exit(2)
