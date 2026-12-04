"""Helpers shared by the generated sample dashboards (storefront.py and studies.py).

A Kit collects one library entry's fixtures and builds its widgets. Every moving series has a shape
(see ../example-shapes.ts), so the modules that use this describe signals and not numbers over time.
"""
import json, re
from datetime import datetime, timedelta, timezone

METRICS, TRACES, RECORDS = 'example-prometheus', 'example-tempo', 'example-records'
PROVIDER = {'metrics': METRICS, 'traces': TRACES, 'records': RECORDS}

def number(value): return round(value, 4) if abs(value) < 1000 else round(value)
def template(value): return re.sub(r'"@@([a-zA-Z0-9_]+)@@"', r'{{\1}}', json.dumps(value, ensure_ascii=False, separators=(',', ':')))
def series(name, labels, base, **shape): return {'name': name, 'labels': labels, 'base': number(base), **({'shape': shape} if shape else {})}
def records(columns, rows): return {'columns': [{'key': key, 'label': label, 'type': kind, **({'unit': unit[0]} if unit else {})} for key, label, kind, *unit in columns], 'rows': rows}

# The windows an availability objective over thirty days reads, for each burn alert preset (see windowsOf in ../slo.ts).
SLO_WINDOWS = {'multiwindow': ['5m', '30m', '1h', '2h', '6h', '1d', '3d', '30d'], 'page': ['5m', '30m', '1h', '6h', '30d']}
def objective_query(config):
    """The query an objective widget compiles from its configuration. catalog.contract.test.ts checks it against compileSloQuery."""
    group = config.get('groupBy')
    total_of = lambda inner: 'sum by (%s)(%s)' % (group, inner) if group else 'sum(%s)' % inner
    relabel = lambda expression, part, window: 'label_replace(label_replace(%s, "slo_part", "%s", "", ""), "slo_window", "%s", "", "")' % (expression, part, window)
    parts = []
    for window in SLO_WINDOWS[config.get('burnAlerts', 'multiwindow')]:
        total = total_of('increase(%s[%s])' % (config['total'], window))
        parts += [relabel(total, 'total', window), relabel('(%s or (0 * %s))' % (total_of('increase(%s[%s])' % (config['bad'], window)), total), 'bad', window)]
    return ' or '.join(parts)

# Cell styles of a record table.
def bar(column, low, high, **extra): return {'column': column, 'display': 'bar', 'min': low, 'max': high, **extra}
def segments(column, low, high, count=10, **extra): return {'column': column, 'display': 'bar-segments', 'min': low, 'max': high, 'segments': count, 'barColorMode': 'value', **extra}
def badge(column, **statuses): return {'column': column, 'display': 'status-badge', 'mappings': [{'value': value.replace('_', ' '), 'status': status} for value, status in statuses.items()]}
def trend(column): return {'column': column, 'display': 'sparkline'}
def history(seed, level, swing=.25, points=24):
    """The JSON a sparkline cell reads: an hourly history that wanders around a level. The dates only order the points."""
    state, value, out, first = seed * 2654435761 % 2**32, level, [], datetime(2026, 11, 1, tzinfo=timezone.utc)
    for hour in range(points):
        state = (state * 1103515245 + 12345) % 2**31
        value = max(0, value + level * swing * (state / 2**31 - .5))
        out.append({'timestamp': (first + timedelta(hours=hour)).strftime('%Y-%m-%dT%H:%M:%SZ'), 'value': round(value, 2)})
    return json.dumps(out, separators=(',', ':'))

def scatter(places, per_weight=.5, spread=(3.2, 4.2), seed=0x2545f491):
    """A fixed scatter of points around each place, heavier where the place is larger: (name, latitude, longitude, weight, draw)."""
    out, state = [], seed
    for name, latitude, longitude, weight in places:
        for point in range(2 + int(weight * per_weight)):
            state = (state * 1103515245 + 12345) % 2**31; east = state / 2**31 - .5
            state = (state * 1103515245 + 12345) % 2**31; north = state / 2**31 - .5
            state = (state * 1103515245 + 12345) % 2**31
            out.append((name + ' ' + str(point + 1), round(latitude + north * spread[0], 2), round(longitude + east * spread[1], 2), weight, state % 1000 / 1000))
    return out

class Kit:
    """One library entry's fixtures, saved queries and widget builders."""
    def __init__(self, entry_id, prefix, folder):
        self.id, self.prefix, self.folder = entry_id, prefix, folder
        self.fixtures, self.queries = [], []

    def fixture(self, key, **content):
        metric = self.prefix + key
        self.fixtures.append({'id': self.id + '-' + key.replace('_', '-'), 'metric': metric, **content})
        return metric

    def saved(self, key, name, description, query, parameters=()):
        """A saved records query, for the event markers of a dashboard. Returns the reference a marker source takes."""
        item = {'schemaVersion': 1, 'id': 'ex-' + self.id + '-' + key, 'name': name, 'description': description, 'tags': ['repository-example', 'paprika', 'sample'],
            'metadata': {'project': 'paprika', 'dataMode': 'synthetic sample'}, 'providerId': RECORDS, 'kind': 'records', 'query': query,
            **({'parameters': [{'name': parameter, 'type': 'string', 'defaultValue': default} for parameter, default in parameters]} if parameters else {})}
        self.queries.append(item)
        return {'id': item['id'], **({'bindings': [{'parameter': parameter, 'source': 'variable', 'variable': parameter} for parameter, _ in parameters]} if parameters else {})}

    @staticmethod
    def marks(reference):
        return {'queryRef': reference, 'timestampColumn': 'started', 'endColumn': 'ended', 'labelColumn': 'title', 'severityColumn': 'severity'}

    @staticmethod
    def table(metric, **filters): return template({'fixture': metric, **({'filters': filters} if filters else {})})

    @staticmethod
    def widget(board, key, title, query, layout, type='timeseries', unit='', options=None, plugin=None, kind='metrics', config=None, **extra):
        x, y, w, h = layout
        # `decimals: None` leaves the number of decimals to the renderer.
        chosen = {key: value for key, value in {'showTooltip': True, 'decimals': 2, **(options or {})}.items() if value is not None}
        item = {'id': board + '-' + key, 'title': title, 'type': 'plugin' if plugin else type, 'providerId': PROVIDER[kind], 'query': query, 'unit': unit,
            'options': chosen, 'layout': {'x': x, 'y': y, 'w': w, 'h': h}, **extra}
        if plugin: item.update(pluginId=plugin, dataKind=kind, config=config or {})
        return item

    def stat(self, board, key, title, query, column, unit='', decimals=0, width=3, **options):
        return self.widget(board, key, title, query, (column * width, 0, width, 2), type='stat', unit=unit, options={'decimals': decimals, 'showSparkline': True, 'sparklinePlacement': 'side', **options})

    def entry(self, title, description, boards, limitation, source):
        """boards: (name, id, title, description, time range, variables, marker source, widgets)."""
        item = {'id': self.id, 'title': title, 'project': 'paprika', 'description': description,
            'source': {'revision': 'working-tree', 'paths': [source]},
            'sample': {'dashboards': [{'schemaVersion': 1, 'id': board_id, 'title': board_title + ' · Sample', 'description': board_description, 'folder': self.folder, 'timeRange': time_range, 'refreshInterval': 0,
                **({'variables': [dict(variable) for variable in variables]} if variables else {}), **({'annotationSource': source_} if source_ else {}), 'widgets': widgets}
                for _, board_id, board_title, board_description, time_range, variables, source_, widgets in boards], **({'savedQueries': self.queries} if self.queries else {})},
            'liveStatus': 'unavailable', 'providers': [], 'coverage': [], 'limitations': [limitation]}
        for _, _, board_title, *_, widgets in boards:
            for widget in widgets:
                item['coverage'].append({'sourceId': widget['id'], 'sourceTitle': widget['title'], 'sourceType': 'paprika-feature', 'sampleWidgetIds': [widget['id']], 'liveWidgetIds': [], 'status': 'unsupported-live',
                    'notes': [board_title + ': supplemental synthetic capability example, not a cloned source dashboard.']})
        return item

LINES = {'showLegend': True, 'showGrid': True, 'seriesColorMode': 'index'}
# Series colours by meaning (see ../series-palette.ts): the status class of a request, and the quantile of a latency.
CLASS_COLORS = [{'label': 'class', 'value': name, 'role': role} for name, role in [('2xx', 'success'), ('3xx', 'traffic'), ('4xx', 'client-error'), ('5xx', 'server-error')]]
QUANTILE_COLORS = [{'label': 'quantile', 'value': name, 'role': name} for name in ['p50', 'p95', 'p99']]
UP_DOWN = [{'value': 0, 'status': 'critical', 'label': 'Down'}, {'value': 1, 'status': 'ok', 'label': 'Up'}]
HEALTH = [{'value': 0, 'status': 'critical', 'label': 'Down'}, {'value': .5, 'status': 'warning', 'label': 'Degraded'}, {'value': 1, 'status': 'ok', 'label': 'Healthy'}]
def history_rows(label, count=8, points=96): return {'maxSeries': count, 'maxPoints': points, 'labelField': label, 'showTimeAxis': True}
