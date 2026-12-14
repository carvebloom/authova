"""Offline guards only; these tests do not certify a real login."""
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import Mock, MagicMock, patch
import urllib.request
import subprocess
import tempfile
import os
import sys
import json

spec = importlib.util.spec_from_file_location('real_login', Path(__file__).resolve().parents[1] / 'real_login_local.py')
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class DriverGuards(unittest.TestCase):
    def test_exact_loopback_origins_only(self):
        self.assertTrue(module.allowed_url(module.CORE + '/a/key/authorize?state=synthetic'))
        for value in ['https://127.0.0.1:43200/', 'http://localhost:43200/',
                      'http://127.0.0.1:43200.evil.test/', 'http://user@127.0.0.1:43200/',
                      'http://127.0.0.1:42100/', module.CORE + '/#unexpected']:
            self.assertFalse(module.allowed_url(value))

    def test_html_fields_and_subject(self):
        page = module.Fields('<form action="/complete"><input name="_csrf" value="synthetic&amp;proof"></form>'
                             '<dl><dd>subject-1</dd><dd>test@example.invalid</dd><dd>app1</dd></dl>')
        self.assertEqual(page.inputs['_csrf'], 'synthetic&proof')
        self.assertEqual(page.actions, ['/complete'])
        self.assertEqual(page.dd, ['subject-1', 'test@example.invalid', 'app1'])

    def test_fail_closed_before_network(self):
        with self.assertRaises(module.GateFailure):
            module.Browser(MagicMock()).call('http://foreign.invalid/')

    def test_incomplete_flow_rejected(self):
        with self.assertRaises(module.GateFailure):
            module.complete(None, '<form action="/password"></form>', module.CORE + '/a/test/ui/flows/id')


class IsolationAndBudget(unittest.TestCase):
    def budget(self):
        with patch.object(module.time, 'monotonic_ns', return_value=10_000_000_000):
            return module.Budget(1_000_000_000, 301_000_000_000, 'host-monotonic')

    def test_real_request_sensitive_redirect_cannot_reach_other_fixture_origins(self):
        for destination in (module.CONSOLE, module.MAIL, module.RP):
            for code in (302, 303):
                for name in ('Authorization', 'Cookie', 'Proxy-Authorization', 'X-CSRF-Token'):
                    for unredirected in (False, True):
                        if unredirected and name == 'Cookie':
                            continue  # Source CookieJar case covered separately.
                        request = urllib.request.Request(module.CORE + '/api/v1/apps')
                        (request.add_unredirected_header if unredirected else request.add_header)(name, 'OWN-CANARY-SECRET')
                        with patch.object(urllib.request.HTTPRedirectHandler, 'redirect_request') as downstream:
                            with self.assertRaisesRegex(module.GateFailure, '^sensitive_cross_origin_redirect$'):
                                module.Redirects(Mock()).redirect_request(request, None, code, '', {}, destination + '/')
                            downstream.assert_not_called()

    def test_clean_redirect_uses_real_request_and_jar_cookie_not_forwarded(self):
        for source, destination in ((module.RP, module.CORE), (module.CORE, module.RP)):
            request = urllib.request.Request(source + '/source')
            request.add_unredirected_header('Cookie', 'SOURCE-COOKIE-CANARY')
            result = module.Redirects(Mock()).redirect_request(request, None, 302, '', {}, destination + '/target')
            self.assertIsInstance(result, urllib.request.Request)
            self.assertFalse(any(k.lower() in ('cookie', 'authorization') for k, _ in result.header_items()))
            self.assertNotIn('SOURCE-COOKIE-CANARY', repr(result.header_items()))

    def test_rp_env_does_not_inherit_own_canary(self):
        with patch.dict(os.environ, {'AUTHOVA_OWN_CANARY': 'OWN-SECRET', 'HTTP_PROXY': 'OWN-PROXY',
                                     'SSL_CERT_FILE': 'OWN-CA', 'GH_TOKEN': 'OWN-TOKEN'}, clear=True):
            env = module.rp_environment(Path('/synthetic/attempt/rp.json'))
        self.assertEqual(set(env), {'PATH','HOME','TMPDIR','LANG','AUTHOVA_DEMO_CONFIG'})
        self.assertFalse(any('OWN-' in v for v in env.values()))

    def test_original_budget_and_no_renewal(self):
        budget = self.budget()
        with patch.object(module.time, 'monotonic_ns', return_value=280_000_000_000):
            self.assertEqual(budget.timeout(), 9)
            with patch.object(module.time, 'sleep') as sleeper:
                with self.assertRaises(module.GateFailure): budget.sleep(10)
                sleeper.assert_not_called()
        with patch.object(module.time, 'monotonic_ns', return_value=290_000_000_000):
            with self.assertRaises(module.GateFailure): budget.timeout()
            self.assertEqual(budget.timeout(20, cleanup=True), 7)
        with patch.object(module.time, 'monotonic_ns', return_value=10_000_000_000):
            for domain, end in [('foreign-clock',301_000_000_000),('host-monotonic',400_000_000_000)]:
                with self.assertRaises(module.GateFailure): module.Budget(1_000_000_000,end,domain)

    def test_cleanup_term_wait_kill_wait_all_bounded(self):
        process = Mock()
        process.poll.return_value = None
        process.wait.side_effect = [subprocess.TimeoutExpired('synthetic',5), -9]
        budget = self.budget()
        with patch.object(module.time, 'monotonic_ns', return_value=289_000_000_000):
            result = module.cleanup_rp(process, budget)
        self.assertEqual(result['state'],'reaped_in_time')
        self.assertEqual([c.kwargs['timeout'] for c in process.wait.call_args_list],[5,3])
        process.terminate.assert_called_once()
        process.kill.assert_called_once()

    def test_cleanup_missing_or_late_wait_unknown(self):
        for late in (False,True):
            process = Mock()
            process.poll.return_value = None
            budget = self.budget()
            if late:
                process.wait.return_value = 0
                process.wait.side_effect = lambda **kwargs: 0
                clock = iter([289_000_000_000,289_000_000_000,298_000_000_000,298_000_000_000])
                context = patch.object(module.time, 'monotonic_ns', side_effect=lambda: next(clock))
            else:
                process.wait.side_effect = subprocess.TimeoutExpired('synthetic',3)
                context = patch.object(module.time, 'monotonic_ns',return_value=289_000_000_000)
            with context:
                self.assertEqual(module.cleanup_rp(process,budget)['state'],'UNKNOWN')
            self.assertTrue(all(c.kwargs['timeout'] > 0 for c in process.wait.call_args_list))

    def test_interrupted_wait_attempts_owned_kill_but_remains_unknown(self):
        process = Mock()
        process.poll.return_value = None
        process.wait.side_effect = module.GateFailure('original_deadline_exhausted')
        budget = self.budget()
        with patch.object(module.time,'monotonic_ns',return_value=289_000_000_000):
            result = module.cleanup_rp(process,budget)
        process.kill.assert_called_once()
        self.assertEqual(result['state'],'UNKNOWN')
        self.assertFalse(result['wait'])

    def test_exclusive_result_and_both_fsync(self):
        with tempfile.TemporaryDirectory(prefix='authova-pure-') as directory:
            path = Path(directory)/'result.json'
            with patch.object(module.os, 'fsync', wraps=module.os.fsync) as sync:
                module.save(path, {'state':'failed','failure':'synthetic_safe_label'})
                self.assertEqual(sync.call_count,2)
            self.assertEqual(path.stat().st_mode & 0o777,0o600)
            with self.assertRaises(FileExistsError): module.save(path,{'state':'finite_pass'})
            self.assertEqual(json.loads(path.read_text())['state'],'failed')

    def test_http_timeout_clips_remaining_original_work_budget(self):
        budget = self.budget()
        browser = module.Browser(budget)
        response = MagicMock()
        response.code = 200
        response.read.return_value = b'{}'
        response.geturl.return_value = module.CORE + '/readyz'
        response.__enter__.return_value = response
        with patch.object(module.time, 'monotonic_ns', return_value=280_000_000_000):
            with patch.object(browser.opener,'open',return_value=response) as opened:
                browser.call(module.CORE + '/readyz')
                self.assertEqual(opened.call_args.kwargs['timeout'],9)
        self.assertEqual(budget.phases[-1]['status'],'completed')

    def test_missing_original_deadline_refused_without_fixture_or_network(self):
        result = subprocess.run([sys.executable,'-B',str(module.ROOT/'scripts/real_login_local.py')],
                                capture_output=True, timeout=2, env={'PATH':'/usr/bin:/bin','LANG':'C'})
        self.assertEqual(result.returncode,2)
        self.assertIn(b'--deadline-monotonic-ns', result.stderr)

    def test_alarm_uses_existing_interval_and_cleanup_reserve(self):
        budget = self.budget()
        with patch.object(module.time,'monotonic_ns',return_value=280_000_000_000):
            with patch.object(module.signal,'setitimer') as timer:
                budget.alarm()
                self.assertEqual(timer.call_args.args[1],9)
                budget.alarm(cleanup=True)
                self.assertEqual(timer.call_args.args[1],17)

    def test_phase_failure_retains_original_interval(self):
        budget = self.budget()
        with patch.object(module.time,'monotonic_ns',return_value=20_000_000_000):
            with self.assertRaises(module.GateFailure):
                with budget.phase('synthetic_phase'): module.require(False,'safe_label')
        self.assertEqual(budget.phases[0]['status'],'failed')
        self.assertEqual(budget.deadline_ns,301_000_000_000)


if __name__ == '__main__':
    unittest.main()
