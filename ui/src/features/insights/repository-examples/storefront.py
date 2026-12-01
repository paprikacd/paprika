"""The Storefront example: three dashboards for a synthetic online shop.

Every moving series has a shape (see ../example-shapes.ts), and series of one service share its scenario. So an
incident shows as an error burst, a latency spike, an outage block, a marker on the charts and a row in the incident
table at the same moment. generate.py appends the entry this module builds.
"""
import json, re

ID = 'paprika-storefront'
PREFIX = 'paprika_example_storefront_'
FOLDER = 'Repository examples/Storefront'
BOARD = {name: 'example-' + ID + '-' + name for name in ['service', 'reliability', 'edge']}
METRICS, TRACES, RECORDS = 'example-prometheus', 'example-tempo', 'example-records'

# service: (weekday peak in requests a second, median latency in ms, share of requests that fail in %)
SERVICES = {'checkout': (920, 86, .05), 'payments': (410, 142, .1), 'catalog': (1840, 38, .03), 'search': (760, 64, .04), 'cart': (580, 52, .05)}
ENDPOINTS = {
 'checkout': ['POST /orders', 'GET /orders/:id', 'POST /orders/:id/confirm', 'GET /shipping-rates', 'POST /coupons/apply'],
 'payments': ['POST /charges', 'POST /refunds', 'GET /charges/:id', 'POST /payment-methods', 'POST /webhooks/psp'],
 'catalog': ['GET /products', 'GET /products/:id', 'GET /categories', 'GET /products/:id/reviews', 'GET /recommendations'],
 'search': ['GET /search', 'GET /suggest', 'GET /search/facets', 'POST /search/click', 'GET /trending'],
 'cart': ['GET /cart', 'POST /cart/items', 'DELETE /cart/items/:id', 'PATCH /cart/items/:id', 'POST /cart/merge'],
}
DEPENDENCIES = {
 'checkout': ['orders-db', 'session-cache', 'order-events', 'payment-gateway'],
 'payments': ['ledger-db', 'fraud-scoring', 'card-network', 'payment-events'],
 'catalog': ['product-db', 'image-store', 'product-cache', 'pricing'],
 'search': ['search-index', 'query-cache', 'catalog-feed', 'ranking-model'],
 'cart': ['session-cache', 'cart-db', 'pricing', 'inventory'],
}
REGIONS = ['ap-southeast-2', 'us-west-2', 'eu-central-1', 'ap-south-1']
BUCKETS = [10, 25, 50, 100, 250, 500, 1000, 2500]
QUANTILES = [('p50', .5), ('p95', .95), ('p99', .99)]
POPS = [  # edge location, latitude, longitude, share of traffic, state
 ('Sydney', -33.87, 151.21, 1, 'Serving'), ('Melbourne', -37.81, 144.96, .62, 'Serving'), ('Singapore', 1.35, 103.82, .81, 'Serving'),
 ('Tokyo', 35.68, 139.69, .55, 'Serving'), ('Mumbai', 19.08, 72.88, .38, 'Degraded'), ('Frankfurt', 50.11, 8.68, .7, 'Serving'),
 ('London', 51.51, -.13, .66, 'Serving'), ('Ashburn', 39.04, -77.49, .74, 'Serving'), ('San Jose', 37.34, -121.89, .58, 'Draining'), ('São Paulo', -23.55, -46.63, .29, 'Serving'),
]
CITIES = [  # where shoppers are, with the weight of each
 ('Sydney', -33.87, 151.21, 9), ('Melbourne', -37.81, 144.96, 8), ('Brisbane', -27.47, 153.03, 4), ('Perth', -31.95, 115.86, 3), ('Adelaide', -34.93, 138.6, 2),
 ('Auckland', -36.85, 174.76, 3), ('Singapore', 1.35, 103.82, 5), ('Jakarta', -6.21, 106.85, 3), ('Tokyo', 35.68, 139.69, 5), ('Seoul', 37.57, 126.98, 3),
 ('Hong Kong', 22.32, 114.17, 3), ('Mumbai', 19.08, 72.88, 4), ('Bengaluru', 12.97, 77.59, 3), ('Dubai', 25.2, 55.27, 2), ('Frankfurt', 50.11, 8.68, 4),
 ('London', 51.51, -.13, 6), ('Paris', 48.86, 2.35, 4), ('Madrid', 40.42, -3.7, 2), ('Stockholm', 59.33, 18.07, 2), ('Dublin', 53.35, -6.26, 2),
 ('New York', 40.71, -74.01, 6), ('Toronto', 43.65, -79.38, 3), ('Chicago', 41.88, -87.63, 3), ('Dallas', 32.78, -96.8, 2), ('Los Angeles', 34.05, -118.24, 5),
 ('San Francisco', 37.77, -122.42, 4), ('Seattle', 47.61, -122.33, 2), ('Mexico City', 19.43, -99.13, 2), ('São Paulo', -23.55, -46.63, 4), ('Johannesburg', -26.2, 28.05, 2),
]

def number(value): return round(value, 4) if abs(value) < 1000 else round(value)
def template(value): return re.sub(r'"@@([a-zA-Z0-9_]+)@@"', r'{{\1}}', json.dumps(value, ensure_ascii=False, separators=(',', ':')))
def series(name, labels, base, **shape): return {'name': name, 'labels': labels, 'base': number(base), **({'shape': shape} if shape else {})}
# The windows an availability objective over thirty days reads, for each burn alert preset (see windowsOf in ../slo.ts).
SLO_WINDOWS = {'multiwindow': ['5m', '30m', '1h', '2h', '6h', '1d', '3d', '30d'], 'page': ['5m', '30m', '1h', '6h', '30d']}
def objective_query(config):
    """The query an objective widget compiles from its configuration. catalog.test.ts checks it against compileSloQuery."""
    group = config.get('groupBy')
    total_of = lambda inner: 'sum by (%s)(%s)' % (group, inner) if group else 'sum(%s)' % inner
    relabel = lambda expression, part, window: 'label_replace(label_replace(%s, "slo_part", "%s", "", ""), "slo_window", "%s", "", "")' % (expression, part, window)
    parts = []
    for window in SLO_WINDOWS[config.get('burnAlerts', 'multiwindow')]:
        total = total_of('increase(%s[%s])' % (config['total'], window))
        parts += [relabel(total, 'total', window), relabel('(%s or (0 * %s))' % (total_of('increase(%s[%s])' % (config['bad'], window)), total), 'bad', window)]
    return ' or '.join(parts)
def records(columns, rows): return {'columns': [{'key': key, 'label': label, 'type': kind, **({'unit': unit[0]} if unit else {})} for key, label, kind, *unit in columns], 'rows': rows}

def build():
    fixtures = []
    def fixture(key, **content):
        metric = PREFIX + key
        fixtures.append({'id': ID + '-' + key.replace('_', '-'), 'metric': metric, **content})
        return metric

    # --- Requests, errors and latency of each service -------------------------------------------------------
    requests, rate, ratio, latency, buckets, up, saturation, endpoints, endpoint_latency, regions, dependencies = ([] for _ in range(11))
    for service, (peak, median, failing) in SERVICES.items():
        for name, share, extra in [('2xx', .925, {}), ('3xx', .02, {'night': .5}), ('4xx', .055, {'amount': .2})]:
            requests.append(series(name, {'service': service, 'class': name}, peak * share, profile='traffic', scenario=service, **extra))
        # Failures follow the traffic and multiply during an incident, so a quiet night does not spend the error budget.
        requests.append(series('5xx', {'service': service, 'class': '5xx'}, peak * failing / 100, profile='traffic', scenario=service, amount=.4, incident=24))
        rate.append(series(service, {'service': service}, peak, profile='traffic', scenario=service))
        ratio.append(series(service, {'service': service}, failing, profile='errors', scenario=service))
        group = 'storefront/latency/' + service
        for name, quantile in QUANTILES:
            latency.append(series(name, {'service': service, 'quantile': name}, median, profile='quantile', q=quantile, spread=.5, group=group, scenario=service))
        for bound in BUCKETS + [None]:
            label = '+Inf' if bound is None else str(bound)
            buckets.append(series('≤ ' + label + ' ms' if bound else 'All requests', {'service': service, 'le': label}, peak,
                profile='histogram', median=median, spread=.5, group=group, scenario=service, **({'le': bound} if bound else {})))
        up.append(series(service, {'service': service}, 1, profile='outage', scenario=service))
        saturation.append(series(service, {'service': service}, 46 + 5 * len(saturation), profile='saturation', scenario=service, max=100))
        for index, endpoint in enumerate(ENDPOINTS[service]):
            share = [.44, .27, .15, .09, .05][index]
            endpoints.append(series(endpoint, {'service': service, 'endpoint': endpoint}, peak * share, profile='traffic', scenario=service))
            endpoint_latency.append(series(endpoint, {'service': service, 'endpoint': endpoint}, median * [1.9, .7, 1.4, 1, 2.3][index], profile='quantile', q=.95, spread=.45, scenario=service, group=group + '/' + endpoint))
        for index, region in enumerate(REGIONS):
            regions.append(series(region, {'service': service, 'region': region}, peak * [.41, .27, .2, .12][index], profile='traffic', scenario=service))
        for index, dependency in enumerate(DEPENDENCIES[service]):
            # The last dependency fails with the service, so its red block sits under the service's own incident.
            scenario = service if index == 3 else 'dependency/' + dependency
            dependencies.append(series(dependency, {'service': service, 'dependency': dependency}, 1, profile='outage', scenario=scenario, amount=.2))
    REQUESTS = fixture('requests', series=requests)
    RATE = fixture('request_rate', series=rate)
    RATIO = fixture('error_ratio', series=ratio)
    LATENCY = fixture('latency', series=latency)
    BUCKET = fixture('latency_bucket', series=buckets)
    UP = fixture('up', series=up)
    SATURATION = fixture('cpu_saturation', series=saturation)
    ENDPOINT = fixture('endpoint_rate', series=endpoints)
    ENDPOINT_LATENCY = fixture('endpoint_latency', series=endpoint_latency)
    REGION = fixture('region_rate', series=regions)
    DEPENDENCY = fixture('dependency_up', series=dependencies)
    sources = [{'scenario': service, 'service': service} for service in SERVICES]
    INCIDENTS = fixture('incidents', incidents={'sources': sources})
    HISTORY = fixture('incident_history', incidents={'sources': sources, 'days': 60})
    MONTH = fixture('incident_month', incidents={'sources': sources, 'days': 30})
    operations = {'checkout': 'POST /orders', 'payments': 'POST /charges', 'catalog': 'GET /products/:id', 'search': 'GET /search', 'cart': 'POST /cart/items'}
    traces = []
    for index, (service, (_, median, _)) in enumerate(SERVICES.items()):
        for step in range(5):
            slow = step in (3, 4)
            traces.append({'traceId': '%016x' % (0x3c6ef372fe94f82b * (index * 12 + step + 1) % 2**64), 'service': service,
                'operation': ENDPOINTS[service][step % 5] if step % 4 else operations[service],
                'durationMs': round(median * ([.6, .8, 1, 4.6, 7.4][step]), 1),
                'status': 'error' if slow and step == 4 else 'ok', 'offsetSeconds': 40 + step * 173 + index * 11})
    TRACE = fixture('traces', traces=traces)

    # --- Reliability -----------------------------------------------------------------------------------------
    monitors = []
    for service in SERVICES:
        for place in ['sydney', 'frankfurt', 'virginia']:
            for check in ['health', 'login', 'browse', 'purchase']:
                name = service + ' · ' + place + ' · ' + check
                labels = {'service': service, 'monitor': name}
                if check == 'purchase': monitors.append(series(name, labels, 1, profile='outage', scenario=service, amount=.2))
                elif (service, place, check) == ('search', 'frankfurt', 'browse'): monitors.append(series(name, labels, 0))
                elif (service, place, check) in [('payments', 'virginia', 'login'), ('cart', 'sydney', 'browse')]: monitors.append(series(name, labels, .5))
                else: monitors.append(series(name, labels, 1))
    MONITOR = fixture('monitor_up', series=monitors)
    SUMMARY = fixture('reliability_summary', series=[item for service, (_, median, failing) in SERVICES.items() for item in [
        series('Availability', {'service': service, 'stat': 'availability'}, 100 - failing * 1.3, profile='level', amount=.0002, max=100),
        series('Time to recover', {'service': service, 'stat': 'recovery'}, 11 + median % 9, profile='walk', amount=.2),
        series('Change failure rate', {'service': service, 'stat': 'change-failure'}, 4 + failing * 60, profile='walk', amount=.15)]])
    weeks = ['6 Oct', '13 Oct', '20 Oct', '27 Oct', '3 Nov', '10 Nov', '17 Nov', '24 Nov']
    RELEASES = fixture('releases', records=records([('week', 'Week starting', 'string'), ('service', 'Service', 'string'), ('releases', 'Releases', 'number'), ('rolled_back', 'Rolled back', 'number')],
        [[week, service, 3 + (index * 7 + position * 5 + len(service)) % 9, 1 if (index + position * 2) % 7 == 0 else 0] for position, week in enumerate(weeks) for index, service in enumerate(SERVICES)]))

    # --- Edge ------------------------------------------------------------------------------------------------
    edge = []
    for name, _, _, share, _ in POPS[:2]:
        edge.append(series(name + ' in', {'pop': name, 'direction': 'inbound'}, 310 * share, profile='traffic', scenario='edge'))
        edge.append(series(name + ' out', {'pop': name, 'direction': 'outbound'}, 1180 * share, profile='traffic', scenario='edge'))
    EDGE = fixture('edge_traffic', series=edge)
    CACHE = fixture('cache_requests', series=[series(result, {'result': result}, 5400 * share, profile='traffic', scenario='edge', **extra)
        for result, share, extra in [('hit', .81, {}), ('miss', .12, {'amount': .25}), ('stale', .04, {'amount': .4}), ('bypass', .03, {'night': .6})]])
    REGION_LATENCY = fixture('region_latency', series=[series(region, {'region': region}, 46 + index * 13, profile='quantile', q=.95, spread=.4, incident=.8, scenario='edge/' + region, group='edge/latency/' + region)
        for index, region in enumerate(REGIONS + ['us-east-1', 'sa-east-1'])])
    EDGE_SUMMARY = fixture('edge_summary', series=[
        series('Inbound', {'stat': 'inbound'}, 760, profile='traffic', scenario='edge'), series('Outbound', {'stat': 'outbound'}, 2890, profile='traffic', scenario='edge'),
        series('Cache hit ratio', {'stat': 'cache-hit'}, 94.2, profile='level', amount=.012, max=100), series('Open connections', {'stat': 'connections'}, 48200, profile='traffic', scenario='edge', integer=True, night=.45)])
    POP_HEALTH = fixture('pop_health', series=[series(name, {'pop': name}, {'Serving': 1, 'Degraded': .5, 'Draining': .5}[state]) for name, _, _, _, state in POPS])
    POP_LOAD = fixture('pop_load', series=[series(name, {'pop': name}, 30 + 45 * share, profile='saturation', scenario='edge', max=100) for name, _, _, share, _ in POPS[:3]])
    LOCATIONS = fixture('edge_locations', records=records([('label', 'Location', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('value', 'Connections', 'number'), ('status', 'State', 'string')],
        [[name, latitude, longitude, round(9400 * share), state] for name, latitude, longitude, share, state in POPS]))
    # Shoppers cluster around cities: a fixed scatter around each, heavier where the city is larger.
    origins, state = [], 0x2545f491
    for city, latitude, longitude, weight in CITIES:
        for point in range(2 + weight // 2):
            state = (state * 1103515245 + 12345) % 2**31; east = state / 2**31 - .5
            state = (state * 1103515245 + 12345) % 2**31; north = state / 2**31 - .5
            state = (state * 1103515245 + 12345) % 2**31
            origins.append([city + ' ' + str(point + 1), round(latitude + north * 3.2, 2), round(longitude + east * 4.2, 2), round(weight * (60 + state % 340))])
    ORIGINS = fixture('request_origins', records=records([('label', 'Area', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('requests', 'Requests', 'number', 'req/s')], origins))
    PATH = fixture('request_path', records=records([('source', 'From', 'string'), ('target', 'To', 'string'), ('value', 'Requests', 'number', 'req/s'), ('status', 'State', 'string')], [
        ['Gateway', 'catalog', 1840, 'Healthy'], ['Gateway', 'search', 760, 'Healthy'], ['Gateway', 'cart', 580, 'Healthy'], ['Gateway', 'checkout', 920, 'Healthy'],
        ['catalog', 'product database', 1500, 'Healthy'], ['search', 'search index', 760, 'Healthy'], ['cart', 'session cache', 560, 'Healthy'], ['checkout', 'payments', 410, 'Degraded'], ['checkout', 'session cache', 380, 'Healthy']]))
    TRANSFER = fixture('transfer_by_content', records=records([('content', 'Content', 'string'), ('kind', 'Kind', 'string'), ('transfer', 'Transfer', 'number', 'GB')], [
        ['Product images', 'Images', 1840], ['Category banners', 'Images', 420], ['Thumbnails', 'Images', 690], ['Storefront bundle', 'Scripts', 310], ['Checkout bundle', 'Scripts', 140],
        ['Product videos', 'Video', 1260], ['Catalog API', 'API', 520], ['Search API', 'API', 230], ['Fonts and styles', 'Static', 95], ['Price feeds', 'API', 60]]))

    # --- Widgets ---------------------------------------------------------------------------------------------
    def widget(board, key, title, query, layout, type='timeseries', unit='', options=None, plugin=None, kind='metrics', config=None, **extra):
        x, y, w, h = layout
        item = {'id': board + '-' + key, 'title': title, 'type': 'plugin' if plugin else type, 'providerId': {'metrics': METRICS, 'traces': TRACES, 'records': RECORDS}[kind], 'query': query, 'unit': unit,
            'options': {'showTooltip': True, 'decimals': 2, **(options or {})}, 'layout': {'x': x, 'y': y, 'w': w, 'h': h}, **extra}
        if plugin: item.update(pluginId=plugin, dataKind=kind, config=config or {})
        return item
    def stat(board, key, title, query, column, unit='', decimals=0, **options):
        return widget(board, key, title, query, (column * 3, 0, 3, 2), type='stat', unit=unit, options={'decimals': decimals, 'showSparkline': True, 'sparklinePlacement': 'side', **options})
    def filtered(metric, **labels): return metric + '{service={{service}}' + ''.join(',%s="%s"' % pair for pair in labels.items()) + '}'
    def table(metric, **filters): return template({'fixture': metric, **({'filters': filters} if filters else {})})
    LINES = {'showLegend': True, 'showGrid': True, 'seriesColorMode': 'index'}
    UP_DOWN = [{'value': 0, 'status': 'critical', 'label': 'Down'}, {'value': 1, 'status': 'ok', 'label': 'Up'}]
    HEALTH = [{'value': 0, 'status': 'critical', 'label': 'Down'}, {'value': .5, 'status': 'warning', 'label': 'Degraded'}, {'value': 1, 'status': 'ok', 'label': 'Healthy'}]
    ERRORS = [{'value': 0, 'status': 'ok', 'label': 'Within budget'}, {'value': .5, 'status': 'warning', 'label': 'Burning budget'}, {'value': 1.5, 'status': 'critical', 'label': 'Fast burn'}]
    SLOW = [{'value': 0, 'status': 'ok', 'label': 'Within objective'}, {'value': 400, 'status': 'warning', 'label': 'Above 400 ms'}, {'value': 900, 'status': 'critical', 'label': 'Above 900 ms'}]
    history = lambda label, count=8: {'maxSeries': count, 'maxPoints': 96, 'labelField': label, 'showTimeAxis': True}
    objective = {'objective': 99.9, 'period': '30d', 'total': filtered(REQUESTS), 'bad': filtered(REQUESTS, **{'class': '5xx'})}
    # Grouped by service, so each selector names the services it reads and the groups are bounded.
    listed = 'service=~"' + '|'.join(SERVICES) + '"'
    objectives = {'objective': 99.9, 'period': '30d', 'total': REQUESTS + '{' + listed + '}', 'bad': REQUESTS + '{' + listed + ',class="5xx"}', 'burnAlerts': 'page', 'groupBy': 'service', 'maxRows': 5}

    service = [
        stat('service', 'request-rate', 'Request rate', filtered(RATE), 0, 'req/s', compare={'window': '1d'}),
        stat('service', 'error-ratio', 'Error ratio', filtered(RATIO), 1, '%', 2, thresholds=ERRORS, compare={'window': '1d', 'good': 'down'}),
        stat('service', 'latency-p95', 'p95 latency', filtered(LATENCY, quantile='p95'), 2, 'ms', thresholds=SLOW, compare={'window': '1d', 'good': 'down'}),
        stat('service', 'cpu', 'CPU saturation', filtered(SATURATION), 3, '%', thresholds=[{'value': 0, 'status': 'ok', 'label': 'Headroom'}, {'value': 75, 'status': 'warning', 'label': 'Busy'}, {'value': 90, 'status': 'critical', 'label': 'Saturated'}]),
        widget('service', 'requests-by-class', 'Requests by status class', filtered(REQUESTS), (0, 2, 7, 5), unit='req/s', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'area', 'maxSeries': 4, 'maxPoints': 144, 'legendDisplay': 'table', 'legendPosition': 'right'}, description='Stacked, so the top edge is all requests. Markers are this service\'s incidents.'),
        widget('service', 'latency-distribution', 'Latency distribution', filtered(BUCKET), (7, 2, 5, 5), unit='ms', options={'decimals': 0, 'showLegend': True}, plugin='distribution-heatmap',
            config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'req/s', 'colorScale': 'linear', 'maxBuckets': 9, 'maxColumns': 48}, description='Darker cells hold more requests. An incident pushes the band up.'),
        widget('service', 'latency-quantiles', 'Latency percentiles', filtered(LATENCY), (0, 7, 7, 5), unit='ms', options={**LINES, 'decimals': 0, 'min': 0, 'referenceLines': [{'value': 400, 'label': 'Objective 400 ms'}]}),
        widget('service', 'objective', 'Availability objective', objective_query(objective), (7, 7, 5, 5), unit='%', options={'decimals': 2}, plugin='slo-summary', config=objective),
        widget('service', 'endpoints', 'Requests by endpoint', filtered(ENDPOINT), (0, 12, 4, 5), type='bar', unit='req/s', options={'decimals': 0, 'showValues': True}),
        widget('service', 'regions', 'Requests by region', filtered(REGION), (4, 12, 3, 5), unit='req/s', options={'decimals': 0, 'showLegend': True}, plugin='pie', config={}),
        widget('service', 'dependencies', 'Dependencies', filtered(DEPENDENCY), (7, 12, 5, 5), options={'decimals': 0, 'thresholds': UP_DOWN}, plugin='status-history', config=history('dependency', 6)),
        widget('service', 'endpoint-latency', 'p95 latency by endpoint', filtered(ENDPOINT_LATENCY), (0, 17, 7, 4), type='table', unit='ms', options={'decimals': 0}),
        widget('service', 'incidents', 'Incidents', table(INCIDENTS, service='@@service@@'), (7, 17, 5, 4), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['started', 'title', 'severity', 'duration'], 'pageSize': 6}),
        widget('service', 'traces', 'Recent traces', '{ resource.paprika.fixture = ' + json.dumps(TRACE) + ' && resource.service.name = {{service}} }', (0, 21, 12, 5), type='traces', unit='ms', kind='traces'),
    ]
    reliability = [
        stat('reliability', 'availability', 'Availability', filtered(SUMMARY, stat='availability'), 0, '%', 3, showSparkline=False, thresholds=[{'value': 0, 'status': 'critical', 'label': 'Below 99.9%'}, {'value': 99.9, 'status': 'ok', 'label': 'Meets 99.9%'}]),
        stat('reliability', 'error-ratio', 'Error ratio', filtered(RATIO), 1, '%', 2, thresholds=ERRORS),
        stat('reliability', 'recovery', 'Time to recover', filtered(SUMMARY, stat='recovery'), 2, 'min'),
        stat('reliability', 'change-failure', 'Change failure rate', filtered(SUMMARY, stat='change-failure'), 3, '%', 1),
        widget('reliability', 'objectives', 'Availability objective by service', objective_query(objectives), (0, 2, 7, 5), unit='%', options={'decimals': 2}, plugin='slo-summary', config=objectives),
        widget('reliability', 'calendar', 'Daily availability', filtered(UP), (7, 2, 5, 5), options={'decimals': 0, 'showLegend': True, 'thresholds': UP_DOWN}, plugin='uptime-calendar', config={'maxDays': 30, 'maxSeries': 1},
            description='One cell for each day. A day with any downtime is mixed.'),
        widget('reliability', 'timeline', 'Availability by service', UP, (0, 7, 7, 7), options={'decimals': 0, 'showLegend': True, 'thresholds': UP_DOWN}, plugin='uptime-timeline', config={'maxDays': 30, 'maxSeries': 5}),
        widget('reliability', 'incident-days', 'Incident minutes by day', table(HISTORY, service='@@service@@'), (0, 14, 3, 9), unit='min', options={'decimals': 0}, plugin='incident-calendar', kind='records',
            config={'date': 'started', 'value': 'duration', 'label': 'title', 'status': 'severity', 'aggregation': 'sum', 'months': 2}),
        widget('reliability', 'monitors', 'Synthetic checks', MONITOR, (3, 20, 9, 3), options={'decimals': 0, 'showLegend': True, 'thresholds': HEALTH}, plugin='status-grid', config={'maxSeries': 96},
            description='Sixty checks from three places. Each cell is the latest result.'),
        widget('reliability', 'releases', 'Releases by week', table(RELEASES), (3, 14, 9, 6), options={'decimals': 0}, plugin='records-bar', kind='records', config={'x': 'week', 'y': ['releases'], 'group': 'service'}),
        widget('reliability', 'incidents', 'Incidents in the last 30 days', table(MONTH), (7, 7, 5, 7), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['started', 'service', 'title', 'severity', 'duration'], 'pageSize': 8}),
    ]
    edge_board = [
        stat('edge', 'inbound', 'Inbound', EDGE_SUMMARY + '{stat="inbound"}', 0, 'Mb/s'),
        stat('edge', 'outbound', 'Outbound', EDGE_SUMMARY + '{stat="outbound"}', 1, 'Mb/s', 1),
        stat('edge', 'cache-hit', 'Cache hit ratio', EDGE_SUMMARY + '{stat="cache-hit"}', 2, '%', 1, thresholds=[{'value': 0, 'status': 'warning', 'label': 'Below 90%'}, {'value': 90, 'status': 'ok', 'label': 'Healthy'}]),
        stat('edge', 'connections', 'Open connections', EDGE_SUMMARY + '{stat="connections"}', 3),
        widget('edge', 'traffic', 'Traffic by edge location', EDGE, (0, 2, 7, 5), unit='Mb/s', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='directional-traffic',
            config={'directionLabel': 'direction', 'outboundValue': 'outbound', 'maxSeries': 4, 'maxPoints': 144, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}, description='Inbound above zero, outbound below.'),
        widget('edge', 'locations', 'Edge locations', table(LOCATIONS), (7, 2, 5, 5), options={'decimals': 0, 'showLegend': True}, plugin='connection-map', kind='records',
            config={'latitude': 'latitude', 'longitude': 'longitude', 'label': 'label', 'value': 'value', 'status': 'status', 'display': 'markers', 'showLocations': False}),
        widget('edge', 'origins', 'Where requests come from', table(ORIGINS), (0, 7, 6, 5), unit='req/s', options={'decimals': 0}, plugin='geo-heatmap', kind='records',
            config={'mode': 'map', 'latitude': 'latitude', 'longitude': 'longitude', 'label': 'label', 'value': 'requests', 'aggregation': 'sum', 'radius': 12, 'maxRecords': 500}),
        widget('edge', 'request-path', 'Request path', table(PATH), (0, 12, 7, 7), unit='req/s', options={'decimals': 0}, plugin='pipeline-topology', kind='records', config={'source': 'source', 'target': 'target', 'value': 'value', 'status': 'status'}),
        widget('edge', 'region-latency', 'p95 latency by region', REGION_LATENCY, (0, 19, 12, 4), unit='ms', options={'decimals': 0}, plugin='small-multiples', config={'maxSeries': 6, 'columns': 6, 'maxPoints': 120}),
        widget('edge', 'cache', 'Cache results', CACHE, (6, 7, 6, 5), unit='req/s', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'bar', 'maxSeries': 4, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}),
        widget('edge', 'pop-health', 'Edge location health', POP_HEALTH, (0, 23, 12, 3), type='heatmap', options={'decimals': 1, 'showLegend': False, 'thresholds': HEALTH}),
        widget('edge', 'pop-load', 'Load by location', POP_LOAD, (7, 16, 5, 3), unit='%', options={'decimals': 0, 'thresholds': [{'value': 0, 'status': 'ok', 'label': 'Headroom'}, {'value': 75, 'status': 'warning', 'label': 'Busy'}, {'value': 90, 'status': 'critical', 'label': 'Full'}]},
            plugin='threshold-gauge', config={'display': 'segmented', 'seriesMode': 'all', 'columns': 1, 'maxSeries': 3, 'segments': 32, 'showThresholds': True, 'showStatus': True}),
        widget('edge', 'transfer', 'Transfer by content', table(TRANSFER), (7, 12, 5, 4), unit='GB', options={'decimals': 0}, plugin='record-treemap', kind='records', config={'label': 'content', 'group': 'kind', 'value': 'transfer'}),
    ]

    variable = {'name': 'service', 'label': 'Service', 'defaultValue': 'checkout', 'options': list(SERVICES)}
    events = {'schemaVersion': 1, 'id': 'ex-' + ID + '-incidents', 'name': 'Storefront incidents', 'description': 'Illustrative incident records for one service, drawn from the schedule its sample series react to.',
        'tags': ['repository-example', 'paprika', 'sample'], 'metadata': {'project': 'paprika', 'dataMode': 'synthetic sample'}, 'providerId': RECORDS, 'kind': 'records',
        'query': table(INCIDENTS, service='@@service@@'), 'parameters': [{'name': 'service', 'type': 'string', 'defaultValue': 'checkout'}]}
    marks = {'queryRef': {'id': events['id'], 'bindings': [{'parameter': 'service', 'source': 'variable', 'variable': 'service'}]}, 'timestampColumn': 'started', 'endColumn': 'ended', 'labelColumn': 'title', 'severityColumn': 'severity'}
    note = 'Illustrative data for a synthetic online shop. '
    boards = [
        ('service', 'Service health', note + 'One service: traffic, errors, latency, its objective and its dependencies. Incidents mark the charts and fill the table.', '24h', [variable], marks, service),
        ('reliability', 'Reliability', note + 'Thirty days: objectives, daily availability, incidents, synthetic checks and releases.', '30d', [variable], None, reliability),
        ('edge', 'Edge and traffic', note + 'The edge network: traffic in both directions, locations, where requests come from and the path they take.', '6h', None, None, edge_board),
    ]
    entry = {'id': ID, 'title': 'Storefront', 'project': 'paprika',
        'description': 'Three dashboards for a synthetic online shop: one service, reliability over thirty days and the edge network. Their sample series follow the day and the week, and an incident shows on every chart of its service at the same moment.',
        'source': {'revision': 'working-tree', 'paths': ['ui/src/features/insights/repository-examples/storefront.py']},
        'sample': {'dashboards': [{'schemaVersion': 1, 'id': BOARD[name], 'title': title + ' · Sample', 'description': description, 'folder': FOLDER, 'timeRange': time_range, 'refreshInterval': 0,
            **({'variables': [dict(item) for item in variables]} if variables else {}), **({'annotationSource': source} if source else {}), 'widgets': widgets}
            for name, title, description, time_range, variables, source, widgets in boards], 'savedQueries': [events]},
        'liveStatus': 'unavailable', 'providers': [], 'coverage': [],
        'limitations': ['Supplementary synthetic coverage: sample series that follow the absolute time, incidents shared between series, event markers, an availability objective and the chart types no source dashboard uses. The queries are sample fixture selectors written on the widgets; there is no live provider equivalent.']}
    for name, title, *_, widgets in boards:
        for item in widgets:
            entry['coverage'].append({'sourceId': item['id'], 'sourceTitle': item['title'], 'sourceType': 'paprika-feature', 'sampleWidgetIds': [item['id']], 'liveWidgetIds': [], 'status': 'unsupported-live',
                'notes': [title + ': supplemental synthetic capability example, not a cloned source dashboard.']})
    return entry, fixtures
