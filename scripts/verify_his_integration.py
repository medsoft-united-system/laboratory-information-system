#!/usr/bin/env python3
"""Exercise the actual Go LIS UI against a fresh, isolated .NET HIS L10."""
import argparse
from datetime import datetime
import html
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import ssl
import subprocess
import tempfile
import time
import urllib.error
import urllib.parse

from integration_support import ROOT, Browser, load_his, public_ca


def commit(path):
    return subprocess.run(['git', '-C', str(path), 'rev-parse', 'HEAD'], capture_output=True,
                          text=True, check=True).stdout.strip()


def sql(docker, suffix, database, query):
    result = subprocess.run([docker.executable, 'exec', '-i', docker.prefix + '-' + suffix,
        'psql', '-U', 'postgres', '-d', database, '-v', 'ON_ERROR_STOP=1', '-At'],
        input=query, text=True, capture_output=True, timeout=30)
    if result.returncode:
        raise ValueError('Isolated ' + suffix + ' SQL check failed.')
    return result.stdout.strip()


def start_lis(tools, docker, image, workspace, ca):
    password = secrets.token_hex(24)
    environment = tools.clean_environment()
    environment.update(POSTGRES_PASSWORD=password, POSTGRES_USER='postgres', POSTGRES_DB='lis')
    name = docker.prefix + '-lis-db'
    docker.start(name, '--network-alias', 'lis-db', '--tmpfs', '/var/lib/postgresql/data:rw',
        '--env', 'POSTGRES_PASSWORD', '--env', 'POSTGRES_USER', '--env', 'POSTGRES_DB',
        'postgres:15.10-alpine', environment=environment)
    deadline = time.monotonic() + 90
    while time.monotonic() < deadline:
        result = subprocess.run([docker.executable, 'exec', name, 'pg_isready', '-U', 'postgres', '-d', 'lis'],
                                capture_output=True, timeout=10)
        if result.returncode == 0:
            break
        time.sleep(0.5)
    else:
        raise ValueError('Isolated LIS PostgreSQL did not become ready.')
    private = workspace / 'lis-private'
    private.mkdir(mode=0o700)
    key = private / 'master.key'
    key.write_bytes(secrets.token_bytes(32))
    key.chmod(0o600)
    shutil.copyfile(public_ca(ca), private / 'ca.pem')
    # Only LIS's own key and the PUBLIC HIS CA enter this container.
    with socket.socket() as listener:
        listener.bind(('127.0.0.1', 0))
        port = listener.getsockname()[1]
    environment = tools.clean_environment()
    environment.update(LIS_HTTP_ADDR='0.0.0.0:8080', LIS_ALLOWED_HOSTS='127.0.0.1:' + str(port),
        LIS_DB_DSN='postgres://postgres:' + password + '@lis-db:5432/lis?sslmode=disable',
        LIS_MASTER_KEY_FILE='/run/lis/master.key', LIS_HIS_CA_FILE='/run/lis/ca.pem',
        LIS_FHIR_LOG_ENABLED='true')
    name = docker.prefix + '-lis'
    docker.start(name, *tools.container_user(), '--publish', '127.0.0.1:' + str(port) + ':8080',
        '--mount', 'type=bind,src=' + str(private) + ',dst=/run/lis,readonly',
        '--env', 'LIS_HTTP_ADDR', '--env', 'LIS_ALLOWED_HOSTS', '--env', 'LIS_DB_DSN',
        '--env', 'LIS_MASTER_KEY_FILE', '--env', 'LIS_HIS_CA_FILE',
        '--env', 'LIS_FHIR_LOG_ENABLED', image, environment=environment)
    browser = Browser('http://127.0.0.1:' + str(port))
    wait_lis(browser)
    return browser


def wait_lis(browser):
    deadline = time.monotonic() + 60
    while time.monotonic() < deadline:
        try:
            browser.request('/health/ready', expected=204)
            return
        except (OSError, ValueError):
            time.sleep(0.5)
    raise ValueError('Actual Go LIS did not become ready.')


def add_paging_orders(doctor, record):
    # The UI page size is 20. Add synthetic orders through the doctor's API.
    catalog = [item for item in doctor.request('GET', '/api/laboratory-tests') if item['isActive']]
    path = '/api/medical-records/' + record['id'] + '/laboratory-analysis-requests'
    for _ in range(6):
        doctor.request('POST', path, {'laboratoryTestDefinitionIds': [item['id'] for item in catalog[:3]],
            'expectedVersions': {item['id']: item['version'] for item in catalog[:3]},
            'comment': 'Synthetic paging acceptance'}, expected=201)


def readback(client, record_id, order_id, value):
    record = client.request('GET', '/api/medical-records/' + record_id)
    orders = [item for item in record['laboratoryAnalysisRequests'] if item['id'] == order_id]
    if len(orders) != 1 or not orders[0].get('result') or orders[0]['result']['value'] != value:
        raise ValueError('The clinician EMR did not contain the LIS result.')
    return orders[0]['result']


def confirm(browser, order, value, expected=303):
    path, form = browser.perform_form(order['id'])
    form['value'] = value
    page, body, location = browser.request(path, form, expected=expected)
    return page, body, location, (path, form)


def history_signature(docker):
    return sql(docker, 'lis-db', 'lis', 'SELECT md5(string_agg(id::text||saved_at::text||'
        'service_request_snapshot::text||observation_snapshot::text,\'\' ORDER BY id)) FROM completed_analyses;')


def check_ui(tools, docker, browser, admin, doctor, reader, record, orders, key, report):
    for path in ('/requests', '/history'):
        _, _, target = browser.request(path, expected=303)
        if target != '/connection':
            raise ValueError('Workspace was accessible before the first connection.')
    browser.configure(key)
    browser.request('/connection', {'csrf': 'invalid', 'version': '1'}, expected=403)
    report['checks'].append('lis_csrf_connection_token_probe_metadata')
    page, body, _ = browser.request('/requests')
    if 'Лабораторный Андрей Учебный' not in body:
        raise ValueError('The actual LIS queue omitted the synthetic patient.')
    browser.request(page.link(rel='next'))
    card = page.link(contains='/requests/' + orders[0]['id'] + '?')
    _, body, _ = browser.request(card)
    if orders[0]['loincCode'] not in body or 'Учебное назначение' not in body:
        raise ValueError('LIS order details did not match HIS.')
    report['checks'].append('lis_queue_pagination_patient_doctor_order')
    _, _, local, attempt = confirm(browser, orders[0], 'Отрицательно')
    browser.request(attempt[0], attempt[1], expected=409)
    browser.request(local)
    result = readback(doctor, record['id'], orders[0]['id'], 'Отрицательно')
    second_view = readback(reader, record['id'], orders[0]['id'], 'Отрицательно')
    if result['id'] != second_view['id']:
        raise ValueError('Doctor and reader saw different observations.')
    local_issued = sql(docker, 'lis-db', 'lis', 'SELECT issued_at::text FROM completed_analyses;')
    if datetime.fromisoformat(local_issued) != datetime.fromisoformat(result['issuedAtUtc']):
        raise ValueError('The result date changed between HIS and LIS.')
    _, body, _ = browser.request('/requests/' + orders[0]['id'])
    if 'Отрицательно' not in body or '/perform' in body:
        raise ValueError('The completed HIS order was not read-only in LIS.')
    report['checks'].append('lis_confirm_his_201_emr_value_issued_readonly_replay_blocked')
    _, journal_body, _ = browser.request('/fhir-log')
    journal = html.unescape(journal_body)
    for expected in ('Запись включена', 'GET', 'POST', '/fhir/metadata', '/fhir/Observation',
                     'HTTP 201', 'application/fhir+json', '"resourceType": "Observation"',
                     '"valueString": "Отрицательно"', 'Authorization: Bearer [скрыто]', result['id']):
        if expected not in journal:
            raise ValueError('The FHIR journal omitted an actual exchange field: ' + expected)
    for forbidden in ('/api/service-auth/token', '/api/service-auth/refresh', key):
        if forbidden in journal:
            raise ValueError('The FHIR journal exposed credentials or a technical authorization request.')
    report['checks'].append('actual_lis_fhir_journal_get_post201_json_redacted')
    # Force only LOCAL persistence to fail; the real HIS receives its one POST normally.
    sql(docker, 'lis-db', 'lis', "CREATE FUNCTION reject_history() RETURNS trigger LANGUAGE plpgsql AS $$ "
        "BEGIN RAISE EXCEPTION 'Synthetic T8 persistence failure'; END $$; "
        "CREATE TRIGGER reject_history BEFORE INSERT ON completed_analyses FOR EACH ROW EXECUTE FUNCTION reject_history();")
    page, body, _, _ = confirm(browser, orders[1], '5.6', expected=503)
    if 'Результат сохранён в клинике, но не добавлен в историю' not in body or sql(docker, 'lis-db', 'lis',
            'SELECT count(*) FROM completed_analyses;') != '1':
        raise ValueError('Post-201 local failure was not reported correctly.')
    readback(doctor, record['id'], orders[1]['id'], '5.6')
    sql(docker, 'lis-db', 'lis', 'DROP TRIGGER reject_history ON completed_analyses; DROP FUNCTION reject_history();')
    page, _, _ = browser.request(page.link(contains='/recover?state='))
    restore_path = '/requests/' + orders[1]['id'] + '/recover'
    form = page.form(restore_path)
    _, _, recovered = browser.request(restore_path, form, expected=303)
    before = history_signature(docker)
    _, _, again = browser.request(restore_path, form, expected=303)
    if again != recovered or history_signature(docker) != before:
        raise ValueError('Recovery rewrote local history.')
    if sql(docker, 'lis-db', 'lis', 'SELECT count(*) FROM completed_analyses;') != '2':
        raise ValueError('Recovery did not produce exactly two local results.')
    report['checks'].append('real_his_201_local_failure_explicit_get_recovery_immutable_repeat')
    # Exercise real refresh before rotating the service key.
    old_refresh = sql(docker, 'lis-db', 'lis', "SELECT md5(refresh_token_ciphertext::text) FROM integration_connections WHERE is_current;")
    sql(docker, 'lis-db', 'lis', "UPDATE integration_connections SET access_expires_at=now()-interval '1 minute' WHERE is_current;")
    browser.request('/requests')
    new_refresh = sql(docker, 'lis-db', 'lis', "SELECT md5(refresh_token_ciphertext::text) FROM integration_connections WHERE is_current;")
    if old_refresh == new_refresh:
        raise ValueError('The real HIS service session was not refreshed.')
    report['checks'].append('real_his_refresh_before_medical_get')
    account_path = '/api/service-accounts/' + report.pop('_accountId')
    current = admin.request('GET', account_path)
    rotated = admin.request('POST', account_path + '/rotate-key', {'version': current['version']})
    browser.request('/requests', expected=502)
    browser.configure(rotated['apiKey'], identity='same')
    browser.request('/requests')
    current = admin.request('GET', account_path)
    admin.request('PUT', account_path + '/active', {'isActive': False, 'version': current['version']})
    browser.request('/requests', expected=502)
    browser.request('/history')
    report['checks'].append('real_his_key_rotation_explicit_reconnect_revocation')
    # Verify both databases contain only the two explicitly performed results.
    for client in (doctor, reader):
        clinical = client.request('GET', '/api/medical-records/' + record['id'])
        if len([item for item in clinical['laboratoryAnalysisRequests'] if item.get('result')]) != 2:
            raise ValueError('HIS contained an unexpected extra result.')
    tables = sql(docker, 'lis-db', 'lis', "SELECT string_agg(table_name,',' ORDER BY table_name) FROM information_schema.tables WHERE table_schema='public';")
    if tables != 'completed_analyses,goose_db_version,integration_connections':
        raise ValueError('LIS persisted an unexpected queue table.')
    current = admin.request('GET', account_path)
    admin.request('PUT', account_path + '/active', {'isActive': True, 'version': current['version']})
    docker.command('restart', docker.prefix + '-lis')
    wait_lis(browser)
    # The old master key must still decrypt credentials after restart.
    sql(docker, 'lis-db', 'lis', "UPDATE integration_connections SET access_expires_at=now()-interval '1 minute' WHERE is_current;")
    page, _, _ = browser.request('/connection')
    _, body, _ = browser.request('/connection/connect', page.form('/connection/connect'))
    if 'Подключено' not in body:
        raise ValueError('The same master key did not decrypt the stored API key after restart.')
    docker.command('stop', docker.prefix + '-his-api')
    _, body, _ = browser.request('/connection/status')
    if json.loads(body)['state'] != 'offline':
        raise ValueError('Passive status did not detect the stopped HIS.')
    browser.request('/health/ready', expected=204)
    for path in (local, recovered):
        _, body, _ = browser.request(path)
        if 'Учебная клиника' not in body or 'Проверочный Учебный' not in body:
            raise ValueError('Full local history was unavailable after restart without HIS.')
    browser.request('/history?' + urllib.parse.urlencode({'q': 'Отрицательно'}))
    browser.request('/requests', expected=503)
    page, _, _ = browser.request('/connection')
    browser.request('/connection/disconnect', page.form('/connection/disconnect'), expected=303)
    browser.request('/requests', expected=303)
    browser.request('/history')
    _, body, _ = browser.request('/connection/status')
    if json.loads(body)['state'] != 'disconnected':
        raise ValueError('Explicit disconnect did not stop the connection.')
    if history_signature(docker) != before:
        raise ValueError('Restart or offline access modified immutable history.')
    report['checks'].append('lis_restart_same_key_full_offline_history_search_no_queue')
    report['checks'].append('connection_gate_passive_online_offline_explicit_disconnect_local_history')


def run(args):
    tools = load_his(args.his_source)
    tools.REPORT_KIND = 'lis-his-t8'
    report_path = tools.validate_report_path(args.report)
    his_commit = commit(args.his_source)
    tools.API_IMAGE = 'medsoft-his:lis-t8-' + his_commit[:7]
    lis_image = 'medsoft-lis:integration-t8'
    docker = tools.DockerRun(args.docker, secrets.token_hex(6))
    report = {'kind': tools.REPORT_KIND, 'schemaVersion': 1, 'status': 'running',
        'hisCommit': his_commit, 'lisCommit': commit(ROOT), 'workingDatabaseUsed': False,
        'checks': [], 'hisUiBrowserChecked': False, 'actualLisUiHttpChecked': False,
        'lisContainerUid': os.getuid() if os.name == 'posix' else None}
    stage = 'build'
    temporary = None
    try:
        docker.command('info')
        if not args.no_build:
            print('Building HIS and LIS images for the isolated stand.', flush=True)
            docker.command('build', '-f', str(Path(args.his_source) / 'Dockerfile.api'), '-t', tools.API_IMAGE,
                           str(Path(args.his_source)), timeout=900)
            docker.command('build', '-t', lis_image, str(ROOT / 'lis'), timeout=600)
        else:
            docker.command('image', 'inspect', tools.API_IMAGE)
            docker.command('image', 'inspect', lis_image)
        report['hisImageId'] = docker.command('image', 'inspect', '--format', '{{.Id}}', tools.API_IMAGE)
        report['lisImageId'] = docker.command('image', 'inspect', '--format', '{{.Id}}', lis_image)
        temporary = tempfile.TemporaryDirectory(prefix='lis-his-t8-')
        workspace = Path(temporary.name).resolve()
        stage = 'isolated_his_start'
        manifest = tools.prepare_security(workspace / 'his-security', args.isu_id)
        ca = public_ca(manifest['caCertificatePath'])
        docker.create_network()
        password = docker.postgres('his-db', 'hospital')
        origin = tools.start_api(docker, workspace / 'his-security', 'Host=his-db;Database=hospital;Username=postgres;Password=' + password)
        context = ssl.create_default_context(cafile=str(ca))
        context.minimum_version = context.maximum_version = ssl.TLSVersion.TLSv1_3
        tools.wait_ready(tools.ApiClient(origin, context))
        tools.verify_tls(origin, ca)
        report['checks'].append('actual_his_tls13_ca_hostname_reject_tls12_untrusted_ca_wrong_name')
        stage = 'isolated_admin_and_clinical_setup'
        print('Preparing synthetic accounts and orders through HIS APIs.', flush=True)
        admin, doctor, reader = tools.prepare_accounts(origin, context, manifest)
        record, orders = tools.prepare_clinical(doctor)
        add_paging_orders(doctor, record)
        created = admin.request('POST', '/api/service-accounts', {'name': 'LIS T8 isolated acceptance'}, expected=201)
        report['_accountId'] = created['account']['id']
        stage = 'actual_lis_start'
        browser = start_lis(tools, docker, lis_image, workspace, ca)
        stage = 'lis_ui_his_acceptance'
        print('Checking the actual LIS UI, EMR results, recovery and offline history.', flush=True)
        check_ui(tools, docker, browser, admin, doctor, reader, record, orders, created['apiKey'], report)
        report['actualLisUiHttpChecked'] = True
        report['status'] = 'passed'
    except (OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        report.update(status='failed', failedStage=stage, failureType=type(error).__name__)
        if isinstance(error, ValueError):
            report['failureMessage'] = str(error)
    except KeyboardInterrupt:
        report.update(status='interrupted', failedStage=stage)
    finally:
        report.pop('_accountId', None)
        # All mounts must be released before the temporary directory is removed.
        leftovers = docker.cleanup()
        if temporary is not None:
            temporary.cleanup()
        report['cleanup'] = 'passed' if not leftovers else 'needs_attention'
        if leftovers:
            report.update(status='failed', leftoverResources=leftovers)
        tools.write_report(report_path, report)
    print('T8 ' + report['status'] + '. Report: ' + str(report_path), flush=True)
    return 0 if report['status'] == 'passed' else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--his-source', default=os.environ.get('HIS_DIR', str(ROOT.parent / 'hospital-information-system')))
    parser.add_argument('--report', default=str(ROOT / 'docs/local/t8-report.json'))
    parser.add_argument('--isu-id', default='408944')
    parser.add_argument('--docker', default='docker')
    parser.add_argument('--no-build', action='store_true')
    args = parser.parse_args()
    try:
        return run(args)
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        print(str(error) if isinstance(error, ValueError) else 'T8 could not start; check the local tools and HIS_DIR.')
        return 1


if __name__ == '__main__':
    raise SystemExit(main())
