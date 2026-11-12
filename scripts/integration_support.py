"""Shared boundaries for the operator launcher and isolated HIS/LIS acceptance."""
import http.cookiejar
from html.parser import HTMLParser
import importlib.util
import json
from pathlib import Path
import ssl
import urllib.error
import urllib.parse
import urllib.request

ROOT = Path(__file__).resolve().parents[1]


def relative_path(path):
    parsed = urllib.parse.urlsplit(path)
    if not path.startswith('/') or path.startswith('//') or parsed.scheme or parsed.netloc or parsed.fragment:
        raise ValueError('Expected a local LIS path; external redirects are refused.')
    return path


class Page(HTMLParser):
    def __init__(self, body):
        super().__init__(convert_charrefs=True)
        self.forms, self.links, self.current = [], [], None
        self.feed(body)

    def handle_starttag(self, tag, attributes):
        attributes = dict(attributes)
        if tag == 'form':
            self.current = {'action': attributes.get('action'), 'values': {}}
            self.forms.append(self.current)
        elif tag == 'input' and self.current is not None and attributes.get('name'):
            self.current['values'][attributes['name']] = attributes.get('value', '')
        elif tag == 'a':
            self.links.append(attributes)

    def handle_endtag(self, tag):
        if tag == 'form':
            self.current = None

    def form(self, action):
        found = [form['values'] for form in self.forms if form['action'] == action]
        if len(found) != 1:
            raise ValueError('Expected exactly one protected LIS form.')
        return dict(found[0])

    def link(self, *, rel=None, contains=None):
        found = [link['href'] for link in self.links if link.get('href') and
                 (rel is None or link.get('rel') == rel) and (contains is None or contains in link['href'])]
        if len(found) != 1:
            raise ValueError('Expected exactly one LIS navigation link.')
        return relative_path(found[0])


def public_ca(path):
    path = Path(path).expanduser().resolve(strict=True)
    raw = path.read_bytes()
    if b'PRIVATE KEY' in raw or b'BEGIN CERTIFICATE' not in raw:
        raise ValueError('LIS must receive only a public CA certificate, never a private key.')
    ssl.create_default_context(cafile=str(path))
    return path


def load_his(path):
    path = Path(path).expanduser().resolve()
    script = path / 'scripts/verify-lab3-integration.py'
    if not script.is_file():
        raise ValueError('HIS checkout needs the L10 integration tools (PR #23 or their merged version). Set HIS_DIR.')
    spec = importlib.util.spec_from_file_location('his_lab3_tools', script)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    required = ('DockerRun', 'prepare_security', 'start_api', 'prepare_accounts', 'prepare_clinical', 'verify_tls')
    if any(not hasattr(module, name) for name in required):
        raise ValueError('The HIS L10 integration tool interface changed; update the reviewed adapter.')
    return module


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, response, code, message, headers, target):
        return None


class Browser:
    def __init__(self, origin, secrets=()):
        parsed = urllib.parse.urlsplit(origin)
        if parsed.scheme != 'http' or parsed.hostname not in ('127.0.0.1', 'localhost') or parsed.path:
            raise ValueError('The isolated LIS browser must use loopback HTTP.')
        self.origin, self.secrets = origin, set(secrets)
        self.client = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def request(self, path, values=None, expected=200, headers=None):
        relative_path(path)
        outgoing = {'Origin': self.origin, 'Sec-Fetch-Site': 'same-origin'}
        outgoing.update(headers or {})
        data = None
        if values is not None:
            outgoing['Content-Type'] = 'application/x-www-form-urlencoded'
            data = urllib.parse.urlencode(values).encode()
        try:
            response = self.client.open(urllib.request.Request(self.origin + path, data=data, headers=outgoing), timeout=60)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            raw = response.read(4 * 1024 * 1024 + 1)
            if len(raw) > 4 * 1024 * 1024:
                raise ValueError('LIS response exceeded the smoke limit.')
            body = raw.decode('utf-8')
            if any(secret and secret in body for secret in self.secrets):
                raise ValueError('A credential appeared in LIS HTML.')
            if response.status != expected:
                raise ValueError('Unexpected LIS HTTP status: ' + str(response.status))
            location = response.headers.get('Location')
            if location:
                relative_path(location)
            return Page(body), body, location

    def configure(self, key, identity='new'):
        self.secrets.add(key)
        page, _, _ = self.request('/connection')
        if any(form['action'] == '/connection/disconnect' for form in page.forms):
            self.request('/connection/disconnect', page.form('/connection/disconnect'), expected=303)
            page, _, _ = self.request('/connection')
        values = page.form('/connection')
        values.update(origin='https://his-api:5201', apiKey=key, identity=identity, name='Учебная клиника')
        self.request('/connection', values, expected=303)
        _, body, _ = self.request('/connection/status')
        if json.loads(body)['state'] != 'online':
            raise ValueError('LIS did not confirm the real HIS connection.')

    def perform_form(self, order_id):
        path = '/requests/' + order_id + '/perform'
        page, _, _ = self.request(path)
        return path, page.form(path)
