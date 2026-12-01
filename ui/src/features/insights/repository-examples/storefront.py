"""The Storefront example: three dashboards for a synthetic online shop.

The layouts follow the widget lab's reference studies (labs/widget-lab/docs/reference): Edge Watch, Reliability Room
and the incident room concept. Every moving series has a shape (see ../example-shapes.ts). Series of one service share
its scenario, and every series of the shop shares its site, so an incident, a release or a rush shows on every chart
it touches at the same moment, as a marker on those charts and as a row in the tables. generate.py appends the entry
this module builds.
"""
import json
from sample_kit import Kit, series, records, objective_query, bar, segments, badge, trend, history, scatter, LINES, UP_DOWN, HEALTH, CLASS_COLORS, QUANTILE_COLORS, history_rows

ID = 'paprika-storefront'
SITE = 'storefront'
BOARD = {name: 'example-' + ID + '-' + name for name in ['service', 'reliability', 'edge']}

# service: (weekday peak in requests a second, median latency in ms, share of requests that fail in %)
# A month of rushes, releases and incidents adds about a third to the failing share: payments spends most of its 0.1% budget.
SERVICES = {'checkout': (920, 86, .045), 'payments': (410, 142, .065), 'catalog': (1840, 38, .02), 'search': (760, 64, .03), 'cart': (580, 52, .04)}
ENDPOINTS = {
 'checkout': ['POST /orders', 'GET /orders/:id', 'POST /orders/:id/confirm', 'GET /shipping-rates', 'POST /coupons/apply', 'GET /cart/summary'],
 'payments': ['POST /charges', 'POST /refunds', 'GET /charges/:id', 'POST /payment-methods', 'POST /webhooks/psp', 'GET /refunds/:id'],
 'catalog': ['GET /products', 'GET /products/:id', 'GET /categories', 'GET /products/:id/reviews', 'GET /recommendations', 'GET /products/:id/stock'],
 'search': ['GET /search', 'GET /suggest', 'GET /search/facets', 'POST /search/click', 'GET /trending', 'GET /search/history'],
 'cart': ['GET /cart', 'POST /cart/items', 'DELETE /cart/items/:id', 'PATCH /cart/items/:id', 'POST /cart/merge', 'GET /cart/shipping'],
}
DEPENDENCIES = {
 'checkout': ['orders-db', 'session-cache', 'order-events', 'payment-gateway'],
 'payments': ['ledger-db', 'fraud-scoring', 'card-network', 'payment-events'],
 'catalog': ['product-db', 'image-store', 'pricing', 'product-cache'],
 'search': ['search-index', 'query-cache', 'catalog-feed', 'ranking-model'],
 'cart': ['session-cache', 'cart-db', 'pricing', 'inventory'],
}
# region: hours its day runs behind the viewer's
REGIONS = {'ap-southeast-2': 0, 'ap-south-1': 4.5, 'eu-central-1': 9, 'us-west-2': 17}  # used by the edge board's latency by region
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

def build():
    kit = Kit(ID, 'paprika_example_storefront_', 'Repository examples/Storefront')
    fixture, widget, stat, table = kit.fixture, kit.widget, kit.stat, kit.table

    # --- Requests, errors and latency of each service -------------------------------------------------------
    requests, rate, ratio, latency, buckets, up, state, saturation, replicas, queue, endpoints, endpoint_latency, regions, dependencies, burn = ([] for _ in range(15))
    for position, (service, (peak, median, failing)) in enumerate(SERVICES.items()):
        shop = {'scenario': service, 'site': SITE}
        # The classes, the endpoints and the regions share the rate's movement, so each set adds up to the request rate.
        for name, share, extra in [('2xx', .925, {}), ('3xx', .02, {}), ('4xx', .055, {})]:
            requests.append(series(name, {'service': service, 'class': name}, peak * share, profile='traffic', group='storefront/requests/' + service, **shop, **extra))
        # Failures follow the traffic, blip at each release and pile up during an incident or a bad release.
        requests.append(series('5xx', {'service': service, 'class': '5xx'}, peak * failing / 100, profile='errors', night=.34, **shop))
        rate.append(series(service, {'service': service}, peak, profile='traffic', group='storefront/requests/' + service, **shop))
        ratio.append(series(service, {'service': service}, failing, profile='errors', **shop))
        group = 'storefront/latency/' + service
        for name, quantile in QUANTILES:
            latency.append(series(name, {'service': service, 'quantile': name}, median, profile='quantile', q=quantile, spread=.5, group=group, **shop))
        for bound in BUCKETS + [None]:
            label = '+Inf' if bound is None else str(bound)
            buckets.append(series('≤ ' + label + ' ms' if bound else 'All requests', {'service': service, 'le': label}, peak,
                profile='histogram', median=median, spread=.5, group=group, **shop, **({'le': bound} if bound else {})))
        # 0 only while a long incident is under way. It is a marker of those hours, not an uptime: requests still succeed.
        up.append(series(service, {'service': service}, 1, profile='outage', scenario=service, amount=.8))
        # 2 healthy, 0 during a long incident, and 1 recovering for eight hours after a major one.
        state.append(series(service, {'service': service}, 2, profile='outage', scenario=service, amount=.8, dip=.5, hold=8))
        saturation.append(series(service, {'service': service}, 44 + 5 * position, profile='saturation', max=100, **shop))
        replicas.append(series(service, {'service': service}, max(4, round(peak / 70)), profile='replicas', min=3, **shop))
        queue.append(series(service, {'service': service}, 24 + 9 * position, profile='queue', **shop))
        for index, endpoint in enumerate(ENDPOINTS[service]):
            # The rate bars show five endpoints: a sixth would overflow the bar legend. The latency table lists all six.
            if index < 5: endpoints.append(series(endpoint, {'service': service, 'endpoint': endpoint}, peak * [.44, .27, .15, .09, .05][index], profile='traffic', group='storefront/requests/' + service, **shop))
            endpoint_latency.append(series(endpoint, {'service': service, 'endpoint': endpoint}, median * [1.9, .7, 1.4, 1, 2.3, 1.6][index], profile='quantile', q=.95, spread=.45, group=group + '/' + endpoint, **shop))
        for index, (region, behind) in enumerate(REGIONS.items()):
            regions.append(series(region, {'service': service, 'region': region}, peak * [.41, .12, .2, .27][index], profile='traffic', group='storefront/requests/' + service, **shop))
        for index, dependency in enumerate(DEPENDENCIES[service]):
            # The last dependency fails with the service, so its red block sits under the service's own incident.
            dependencies.append(series(dependency, {'service': service, 'dependency': dependency}, 1, profile='outage', scenario=service if index == 3 else 'dependency/' + dependency, amount=.2))
        # The burn rate is the failing share over the 0.1% the objective allows. A window smooths what the error ratio shows sharply.
        burn.append(series('1h burn rate', {'service': service, 'window': '1h'}, failing * 10, profile='errors', amount=.45, jitter=.12, incident=7, release=.4, surge=.5, **shop))
        burn.append(series('6h burn rate', {'service': service, 'window': '6h'}, failing * 10, profile='errors', amount=.3, jitter=.03, incident=3, release=.1, surge=.25, **shop))
    REQUESTS = fixture('requests', series=requests)
    RATE = fixture('request_rate', series=rate)
    RATIO = fixture('error_ratio', series=ratio)
    LATENCY = fixture('latency', series=latency)
    BUCKET = fixture('latency_bucket', series=buckets)
    UP = fixture('steady', series=up)
    STATE = fixture('service_state', series=state)
    SATURATION = fixture('cpu_saturation', series=saturation)
    REPLICAS = fixture('replicas', series=replicas)
    QUEUE = fixture('work_queue', series=queue)
    ENDPOINT = fixture('endpoint_rate', series=endpoints)
    ENDPOINT_LATENCY = fixture('endpoint_latency', series=endpoint_latency)
    REGION = fixture('region_rate', series=regions)
    DEPENDENCY = fixture('dependency_up', series=dependencies)
    BURN = fixture('burn_rate', series=burn)
    sources = [{'scenario': service, 'service': service} for service in SERVICES]
    # Incidents, releases and rushes of the requested range; and the incidents of the last 30 and 60 days.
    EVENTS = fixture('events', incidents={'sources': sources, 'releases': True, 'site': SITE})
    MONTH = fixture('incident_month', incidents={'sources': sources, 'days': 30, 'major': True})
    HISTORY = fixture('incident_history', incidents={'sources': sources, 'days': 60, 'major': True})
    MAJOR = fixture('major_incidents', incidents={'sources': sources, 'major': True})
    operations = {'checkout': 'POST /orders', 'payments': 'POST /charges', 'catalog': 'GET /products/:id', 'search': 'GET /search', 'cart': 'POST /cart/items'}
    traces = []
    for index, (service, (_, median, _)) in enumerate(SERVICES.items()):
        for step in range(5):
            traces.append({'traceId': '%016x' % (0x3c6ef372fe94f82b * (index * 12 + step + 1) % 2**64), 'service': service,
                'operation': ENDPOINTS[service][step % 5] if step % 4 else operations[service],
                'durationMs': round(median * ([.6, .8, 1, 4.6, 7.4][step]), 1), 'status': 'error' if step == 4 else 'ok', 'offsetSeconds': 40 + step * 173 + index * 11})
    TRACE = fixture('traces', traces=traces)

    # --- Reliability -----------------------------------------------------------------------------------------
    monitors = []
    for service in SERVICES:
        for place in ['sydney', 'singapore', 'mumbai', 'frankfurt', 'virginia', 'oregon']:
            for check in ['health', 'login', 'browse', 'search', 'product page', 'add to cart', 'coupon', 'shipping', 'purchase', 'receipt', 'refund', 'webhook']:
                name = service + ' · ' + place + ' · ' + check
                labels = {'service': service, 'monitor': name}
                if check == 'purchase': monitors.append(series(name, labels, 1, profile='outage', scenario=service, amount=.2))
                elif (service, place, check) == ('search', 'frankfurt', 'browse'): monitors.append(series(name, labels, 0))
                elif (service, place, check) in [('payments', 'virginia', 'login'), ('cart', 'sydney', 'browse'), ('catalog', 'mumbai', 'search'), ('checkout', 'oregon', 'refund'), ('search', 'mumbai', 'health')]: monitors.append(series(name, labels, .5))
                else: monitors.append(series(name, labels, 1))
    MONITOR = fixture('monitor_up', series=monitors)
    SUMMARY = fixture('reliability_summary', series=[item for service, (_, median, failing) in SERVICES.items() for item in [
        # A thirty-day figure moves slowly, so it wanders and does not jitter.
        series('Availability', {'service': service, 'stat': 'availability'}, 100 - failing * 1.35, profile='walk', amount=.00025, jitter=.00001, max=100, incident=0),
        series('Time to recover', {'service': service, 'stat': 'recovery'}, 11 + median % 9, profile='walk', amount=.2),
        # One release in five is rolled back (see releasesOf in ../example-shapes.ts).
        series('Change failure rate', {'service': service, 'stat': 'change-failure'}, 19 + failing * 30, profile='walk', amount=.12)]])
    weeks = ['6 Oct', '13 Oct', '20 Oct', '27 Oct', '3 Nov', '10 Nov', '17 Nov', '24 Nov']
    # Releases a week for each service, in SERVICES order: 20 Oct is the quiet week and 27 Oct the busy one.
    RELEASE_COUNTS = [[7, 9, 4, 13, 8, 6, 9, 11], [5, 4, 3, 10, 6, 4, 7, 5], [9, 12, 6, 14, 10, 8, 11, 13], [6, 7, 3, 12, 5, 9, 8, 4], [8, 11, 5, 13, 7, 6, 10, 9]]
    RELEASES = fixture('releases', records=records([('week', 'Week starting', 'string'), ('service', 'Service', 'string'), ('releases', 'Releases', 'number'), ('rolled_back', 'Rolled back', 'number')],
        # About one release in five is rolled back, and never more than half of a week's releases.
        [[week, service, RELEASE_COUNTS[index][position], min(RELEASE_COUNTS[index][position] // 2, 1 + (index + position * 2) % 3)] for position, week in enumerate(weeks) for index, service in enumerate(SERVICES)]))

    # --- Edge ------------------------------------------------------------------------------------------------
    EDGE = fixture('edge_traffic', series=[
        series('Ingress', {'direction': 'inbound'}, 842, profile='traffic', scenario='edge', site=SITE, amount=.16, jitter=.11, night=.5, group='storefront/edge/in'),
        series('Egress', {'direction': 'outbound'}, 318, profile='traffic', scenario='edge', site=SITE, amount=.18, jitter=.13, night=.5, group='storefront/edge/out')])
    EDGE_SUMMARY = fixture('edge_summary', series=[
        # About the share of blocked requests in the outcomes chart (1,500 of 59,300 a minute), moving with it.
        series('Blocked traffic', {'stat': 'blocked'}, 2.5, profile='errors', scenario='edge/waf', site=SITE, incident=6, release=0, group='storefront/edge/blocked'),
        series('Active connections', {'stat': 'connections'}, 18400, profile='traffic', scenario='edge', site=SITE, integer=True, night=.5, jitter=.03),
        series('Cache hit ratio', {'stat': 'cache-hit'}, 94.2, profile='level', amount=.012, max=100, dip=.2, scenario='edge', site=SITE)])
    OUTCOMES = fixture('request_outcomes', series=[
        series('Allowed', {'outcome': 'allowed'}, 43000, profile='traffic', scenario='edge', site=SITE, night=.5, jitter=.07),
        series('Challenged', {'outcome': 'challenged'}, 14800, profile='traffic', scenario='edge/waf', site=SITE, night=.6, amount=.3, jitter=.15),
        series('Blocked', {'outcome': 'blocked'}, 1500, profile='errors', scenario='edge/waf', site=SITE, night=.6, incident=6, release=0, group='storefront/edge/blocked')])
    # Hosts under .example and addresses from the documentation ranges: none of them is a real network.
    DESTINATIONS = fixture('top_destinations', records=records([('destination', 'Destination', 'string'), ('traffic', 'Traffic', 'number', 'Mb/s'), ('share', 'Share', 'number', '%')], [
        ['images.storefront.example', 428.12, 18.3], ['video.storefront.example', 312.47, 13.4], ['www.storefront.example', 198.31, 8.5], ['api.storefront.example', 162.09, 6.9], ['static.storefront.example', 126.61, 5.4],
        ['search.storefront.example', 98.14, 4.2], ['checkout.storefront.example', 84.37, 3.6], ['psp.payments.example', 73.21, 3.1], ['feeds.partners.example', 62.48, 2.7], ['hooks.partners.example', 58.33, 2.5]]))
    RISK = fixture('risk_by_source', records=records([('source', 'Source', 'string'), ('requests', 'Requests', 'string'), ('risk', 'Risk', 'number'), ('status', 'Status', 'string')], [
        ['AS64496', history(1, 420, .5), 82, 'Blocking'], ['AS64511', history(6, 150, .7), 74, 'Blocking'], ['AS65010', history(2, 310, .6), 64, 'Challenging'], ['AS65021', history(7, 240, .5), 58, 'Challenging'],
        ['AS64500', history(3, 180, .4), 51, 'Monitoring'], ['AS65536', history(8, 130, .3), 37, 'Monitoring'], ['AS65550', history(4, 260, .2), 18, 'Allowed'], ['AS64512', history(5, 90, .3), 12, 'Allowed'], ['AS65540', history(9, 95, .4), 27, 'Monitoring']]))
    BLOCKED = fixture('blocked_requests', records=records([('seen', 'Seen', 'string'), ('source', 'Source', 'string'), ('destination', 'Destination', 'string'), ('rule', 'Rule', 'string'), ('count', 'Count', 'number'), ('status', 'Status', 'string')], [
        ['1 min ago', '203.0.113.77 (AS64496)', '10.42.0.15:443', 'geo-block: country', 124, 'Blocked'], ['3 min ago', '198.51.100.23 (AS65010)', '172.16.5.10:80', 'rule: sql-injection', 37, 'Blocked'],
        ['4 min ago', '203.0.113.140 (AS65021)', '10.42.1.8:8080', 'rule: scanner-detect', 221, 'Blocked'], ['7 min ago', '192.0.2.61 (AS65536)', '10.42.0.22:22', 'geo-block: tor-exit', 18, 'Blocked'],
        ['9 min ago', '192.0.2.14 (AS64500)', '10.42.0.15:443', 'rate limit: 600 a minute', 412, 'Challenged'], ['12 min ago', '198.51.100.201 (AS64511)', '10.42.2.4:443', 'bot score below 30', 96, 'Challenged'],
        ['14 min ago', '203.0.113.9 (AS65010)', '10.42.0.15:443', 'rule: path-traversal', 53, 'Blocked']]))
    points = scatter(CITIES)
    GEOGRAPHY = fixture('connection_geography', records=records([('label', 'Area', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('value', 'Connections', 'number'), ('status', 'Risk', 'string')],
        [[name, latitude, longitude, round(weight * (60 + draw * 340)), 'High' if draw > .93 else 'Medium' if draw > .74 else 'Low'] for name, latitude, longitude, weight, draw in points]))
    ORIGINS = fixture('request_origins', records=records([('label', 'Area', 'string'), ('latitude', 'Latitude', 'number'), ('longitude', 'Longitude', 'number'), ('requests', 'Requests', 'number', 'req/s')],
        [[name, latitude, longitude, round(weight * (60 + draw * 340))] for name, latitude, longitude, weight, draw in points]))
    CACHE = fixture('cache_requests', series=[series(result, {'result': result}, 5400 * share, profile='traffic', scenario='edge', site=SITE, **extra)
        for result, share, extra in [('hit', .81, {}), ('miss', .12, {'amount': .25, 'jitter': .1}), ('stale', .04, {'amount': .4, 'jitter': .15}), ('bypass', .03, {'night': .6})]])
    REGION_LATENCY = fixture('region_latency', series=[series(region, {'region': region}, 46 + index * 13, profile='quantile', q=.95, spread=.4, incident=.8, scenario='edge/' + region, group='edge/latency/' + region, site=SITE, phase=behind)
        for index, (region, behind) in enumerate(list(REGIONS.items()) + [('us-east-1', 14), ('sa-east-1', 13)])])
    POP_HEALTH = fixture('pop_health', series=[series(name, {'pop': name}, {'Serving': 99.99 - index * .003, 'Degraded': 97.42, 'Draining': 99.2}[status]) for index, (name, _, _, _, status) in enumerate(POPS)])
    POP_LOAD = fixture('pop_load', series=[series(name, {'pop': name}, 22 + 30 * share, profile='saturation', scenario='edge', site=SITE, max=100) for name, _, _, share, _ in POPS[:8]])
    PATH = fixture('request_path', records=records([('source', 'From', 'string'), ('target', 'To', 'string'), ('value', 'Requests', 'number', 'req/s'), ('status', 'State', 'string')], [
        ['Gateway', 'catalog', 1840, 'Healthy'], ['Gateway', 'search', 760, 'Healthy'], ['Gateway', 'cart', 580, 'Healthy'], ['Gateway', 'checkout', 920, 'Healthy'],
        ['catalog', 'product database', 1500, 'Healthy'], ['search', 'search index', 760, 'Healthy'], ['cart', 'session cache', 560, 'Healthy'], ['checkout', 'payments', 410, 'Degraded'], ['checkout', 'session cache', 380, 'Healthy']]))
    TRANSFER = fixture('transfer_by_content', records=records([('content', 'Content', 'string'), ('kind', 'Kind', 'string'), ('transfer', 'Transfer', 'number', 'GB')], [
        ['Product images', 'Images', 1840], ['Category banners', 'Images', 420], ['Thumbnails', 'Images', 690], ['Storefront bundle', 'Scripts', 310], ['Checkout bundle', 'Scripts', 140],
        ['Product videos', 'Video', 1260], ['Catalog API', 'API', 520], ['Search API', 'API', 230], ['Fonts and styles', 'Static', 95], ['Price feeds', 'API', 60]]))

    # --- Widgets ---------------------------------------------------------------------------------------------
    def filtered(metric, **labels): return metric + '{service={{service}}' + ''.join(',%s="%s"' % pair for pair in labels.items()) + '}'
    # The same lines as the burn chart: 0.2% is twice the 0.1% the objective allows, and 0.6% six times.
    ERRORS = [{'value': 0, 'status': 'ok', 'label': 'Within budget'}, {'value': .2, 'status': 'warning', 'label': '2× burn'}, {'value': .6, 'status': 'critical', 'label': '6× burn'}]
    LONG = [{'value': 0, 'status': 'critical', 'label': 'Long incident'}, {'value': 1, 'status': 'ok', 'label': 'Steady'}]
    SLOW = [{'value': 0, 'status': 'ok', 'label': 'Within objective'}, {'value': 400, 'status': 'warning', 'label': 'Above 400 ms'}, {'value': 900, 'status': 'critical', 'label': 'Above 900 ms'}]
    BUSY = [{'value': 0, 'status': 'ok', 'label': 'Headroom'}, {'value': 75, 'status': 'warning', 'label': 'Busy'}, {'value': 90, 'status': 'critical', 'label': 'Saturated'}]
    FULL = [{'value': 0, 'status': 'ok', 'label': 'Headroom'}, {'value': 90, 'status': 'critical', 'label': 'Saturated'}]
    WHEN = ['when', 'title', 'severity', 'duration']
    SEVERITY = badge('severity', critical='critical', warning='warning', info='info')
    objective = {'objective': 99.9, 'period': '30d', 'total': filtered(REQUESTS), 'bad': filtered(REQUESTS, **{'class': '5xx'})}
    # Grouped by service, so each selector names the services it reads and the groups are bounded.
    listed = 'service=~"' + '|'.join(SERVICES) + '"'
    objectives = {'objective': 99.9, 'period': '30d', 'total': REQUESTS + '{' + listed + '}', 'bad': REQUESTS + '{' + listed + ',class="5xx"}', 'burnAlerts': 'page', 'groupBy': 'service', 'maxRows': 5}

    service = [
        stat('service', 'request-rate', 'Request rate', filtered(RATE), 0, 'req/s', 1, compare={'window': '1d'}),
        stat('service', 'error-ratio', 'Error ratio', filtered(RATIO), 1, '%', 2, thresholds=ERRORS, compare={'window': '1d', 'good': 'down'}),
        stat('service', 'latency-p95', 'p95 latency', filtered(LATENCY, quantile='p95'), 2, 'ms', thresholds=SLOW, compare={'window': '1d', 'good': 'down'}),
        stat('service', 'replicas', 'Replicas', filtered(REPLICAS), 3, compare={'window': '1d'}),
        widget('service', 'requests-by-class', 'Requests by status class', filtered(REQUESTS), (0, 2, 7, 5), unit='req/s', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'area', 'maxSeries': 4, 'maxPoints': 240, 'legendDisplay': 'table', 'legendPosition': 'right', 'seriesColors': CLASS_COLORS}, description='Stacked, so the top edge is all requests. The markers are this service\'s rushes, releases and incidents.'),
        widget('service', 'latency-distribution', 'Latency distribution', filtered(BUCKET), (7, 2, 5, 5), unit='ms', options={'decimals': 0, 'showLegend': True}, plugin='distribution-heatmap',
            config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'req/s', 'colorScale': 'linear', 'maxBuckets': 9, 'maxColumns': 72}, description='Darker cells hold more requests. A rush or an incident pushes the band up.'),
        widget('service', 'latency-quantiles', 'Latency percentiles', filtered(LATENCY), (0, 7, 7, 4), unit='ms', options={'showLegend': True, 'showGrid': True, 'seriesColors': QUANTILE_COLORS, 'decimals': 0, 'min': 0, 'referenceLines': [{'value': 400, 'label': 'Objective 400 ms'}]}),
        widget('service', 'objective', 'Availability objective', objective_query(objective), (7, 7, 5, 4), unit='%', options={'decimals': 2}, plugin='slo-summary', config=objective),
        widget('service', 'cpu', 'CPU saturation', filtered(SATURATION), (0, 11, 4, 4), unit='%', options={'decimals': 0, 'min': 0, 'display': 'area', 'showGrid': True, 'thresholds': FULL},
            description='A rush pins the pods at their limit until more replicas arrive.'),
        widget('service', 'replica-count', 'Replicas', filtered(REPLICAS), (4, 11, 4, 4), options={'decimals': 0, 'min': 0, 'curve': 'step', 'showGrid': True}, description='The autoscaler follows the load a few minutes late.'),
        widget('service', 'queue', 'Work queue', filtered(QUEUE), (8, 11, 4, 4), unit='jobs', options={'decimals': 0, 'min': 0, 'display': 'area', 'showGrid': True}, description='Work piles up during a rush or an incident and drains afterwards.'),
        widget('service', 'endpoints', 'Requests by endpoint', filtered(ENDPOINT), (0, 15, 4, 5), type='bar', unit='req/s', options={'decimals': 0, 'showValues': True}),
        widget('service', 'regions', 'Requests by region', filtered(REGION), (4, 15, 3, 5), unit='req/s', options={'decimals': 0, 'showLegend': True}, plugin='pie', config={}),
        widget('service', 'dependencies', 'Dependencies', filtered(DEPENDENCY), (7, 15, 5, 5), options={'decimals': 0, 'thresholds': UP_DOWN}, plugin='status-history', config=history_rows('dependency', 6)),
        widget('service', 'endpoint-latency', 'p95 latency by endpoint', filtered(ENDPOINT_LATENCY), (0, 20, 7, 4), type='table', unit='ms', options={'decimals': None}),
        widget('service', 'incidents', 'Rushes, releases and incidents', table(EVENTS, service='@@service@@'), (7, 20, 5, 4), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': WHEN, 'pageSize': 5, 'density': 'compact', 'cellStyles': [SEVERITY]}),
        widget('service', 'traces', 'Recent traces', '{ resource.paprika.fixture = ' + json.dumps(TRACE) + ' && resource.service.name = {{service}} }', (0, 24, 12, 5), type='traces', unit='ms', kind='traces'),
    ]
    reliability = [
        stat('reliability', 'availability', 'Achieved availability', filtered(SUMMARY, stat='availability'), 0, '%', 3, thresholds=[{'value': 0, 'status': 'critical', 'label': 'Below 99.9%'}, {'value': 99.9, 'status': 'ok', 'label': 'Meets 99.9%'}]),
        stat('reliability', 'error-ratio', 'Error ratio', filtered(RATIO), 1, '%', 2, thresholds=ERRORS),
        stat('reliability', 'recovery', 'Time to recover', filtered(SUMMARY, stat='recovery'), 2, 'min'),
        stat('reliability', 'change-failure', 'Change failure rate', filtered(SUMMARY, stat='change-failure'), 3, '%', 1),
        widget('reliability', 'burn', 'Availability burn rate', filtered(BURN), (0, 2, 7, 4), unit='×', options={**LINES, 'decimals': 2, 'min': 0,
            'thresholds': [{'value': 0, 'status': 'ok', 'label': 'Within budget'}, {'value': 2, 'status': 'warning', 'label': '2× threshold'}, {'value': 6, 'status': 'critical', 'label': 'Fast burn'}]},
            description='How fast the error budget is being spent: at 1× it lasts exactly the month. The bands are this service\'s major incidents.'),
        widget('reliability', 'objectives', 'Objectives by service', objective_query(objectives), (7, 2, 5, 4), unit='%', options={'decimals': 2}, plugin='slo-summary', config=objectives),
        widget('reliability', 'state', 'State by service', STATE, (0, 6, 8, 5), options={'decimals': 0, 'thresholds': [{'value': 0, 'status': 'critical', 'label': 'Long incident'}, {'value': 1, 'status': 'warning', 'label': 'Recovering'}, {'value': 2, 'status': 'ok', 'label': 'Healthy'}]},
            plugin='status-history', config=history_rows('service', 5, 120)),
        widget('reliability', 'calendar', 'Days with a long incident', filtered(UP), (8, 6, 4, 5), options={'decimals': 0, 'showLegend': True, 'thresholds': LONG}, plugin='uptime-calendar', config={'maxDays': 30, 'maxSeries': 1},
            description='One cell for each day. A day that held part of a long incident is mixed.'),
        widget('reliability', 'incidents', 'Recent incidents', table(MONTH, kind='incident'), (0, 11, 12, 5), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['when', 'service', 'title', 'duration', 'detail', 'state'], 'pageSize': 8, 'density': 'compact', 'cellStyles': [badge('state', Resolved='ok', Ongoing='warning')]}),
        widget('reliability', 'incident-days', 'Incident minutes by day', table(HISTORY, service='@@service@@', kind='incident'), (0, 16, 3, 9), unit='min', options={'decimals': 0}, plugin='incident-calendar', kind='records',
            config={'date': 'started', 'value': 'duration', 'label': 'title', 'status': 'severity', 'aggregation': 'sum', 'months': 2}),
        widget('reliability', 'timeline', 'Long incidents by service', UP, (3, 16, 9, 6), options={'decimals': 0, 'showLegend': True, 'thresholds': LONG}, plugin='uptime-timeline', config={'maxDays': 30, 'maxSeries': 5}),
        widget('reliability', 'monitors', 'Synthetic checks', MONITOR, (3, 22, 9, 3), options={'decimals': 0, 'showLegend': True, 'thresholds': HEALTH}, plugin='status-grid', config={'maxSeries': 360},
            description='Twelve journeys through each service, from six places. Each cell is the latest result.'),
        widget('reliability', 'releases', 'Releases by week', table(RELEASES), (0, 25, 12, 4), options={'decimals': 0}, plugin='records-bar', kind='records', config={'x': 'week', 'y': ['releases'], 'group': 'service'}),
    ]
    edge_board = [
        # The two traffic stats read the series the chart beside them draws.
        stat('edge', 'inbound', 'Ingress traffic', EDGE + '{direction="inbound"}', 0, 'Mb/s', 1, compare={'window': '1d'}, statIcon='activity'),
        stat('edge', 'outbound', 'Egress traffic', EDGE + '{direction="outbound"}', 1, 'Mb/s', 1, compare={'window': '1d'}, statIcon='activity'),
        stat('edge', 'blocked', 'Blocked traffic', EDGE_SUMMARY + '{stat="blocked"}', 2, '%', 2, compare={'window': '1d', 'good': 'down'}, statIcon='shield',
            thresholds=[{'value': 0, 'status': 'ok', 'label': 'Usual'}, {'value': 4, 'status': 'warning', 'label': 'Raised'}, {'value': 8, 'status': 'critical', 'label': 'Under attack'}]),
        stat('edge', 'connections', 'Active connections', EDGE_SUMMARY + '{stat="connections"}', 3, compare={'window': '1d'}, statIcon='network'),
        widget('edge', 'traffic', 'Network traffic', EDGE, (0, 2, 7, 5), unit='Mb/s', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='directional-traffic',
            config={'directionLabel': 'direction', 'outboundValue': 'outbound', 'symmetricAxis': True, 'maxSeries': 2, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}, description='Ingress above zero, egress below.'),
        widget('edge', 'destinations', 'Top destinations', table(DESTINATIONS), (7, 2, 5, 5), plugin='record-table', kind='records', options={'decimals': 2},
            config={'columns': ['destination', 'traffic', 'share'], 'pageSize': 10, 'density': 'compact', 'showRowNumbers': True, 'cellStyles': [bar('traffic', 0, 450, unit='Mb/s')]}),
        widget('edge', 'geography', 'Connection geography', table(GEOGRAPHY), (0, 7, 4, 5), options={'decimals': 0, 'showLegend': True}, plugin='connection-map', kind='records',
            config={'latitude': 'latitude', 'longitude': 'longitude', 'label': 'label', 'value': 'value', 'status': 'status', 'display': 'density', 'showLocations': False, 'maxPoints': 200}),
        widget('edge', 'outcomes', 'Request outcomes', OUTCOMES, (4, 7, 4, 5), unit='req/min', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'bar', 'maxSeries': 3, 'maxPoints': 36, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}),
        widget('edge', 'risk', 'Risk by source', table(RISK), (8, 7, 4, 5), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['source', 'requests', 'risk', 'status'], 'pageSize': 9, 'density': 'compact', 'cellStyles': [trend('requests'),
                segments('risk', 0, 100, 5, thresholds=[{'value': 0, 'status': 'ok', 'label': 'Low'}, {'value': 40, 'status': 'warning', 'label': 'Raised'}, {'value': 70, 'status': 'critical', 'label': 'High'}]),
                badge('status', Blocking='critical', Challenging='warning', Monitoring='info', Allowed='ok')]}),
        widget('edge', 'blocked-requests', 'Recent blocked requests', table(BLOCKED), (0, 12, 12, 4), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['seen', 'source', 'destination', 'rule', 'count', 'status'], 'pageSize': 7, 'density': 'compact', 'cellStyles': [badge('status', Blocked='critical', Challenged='warning')]}),
        widget('edge', 'origins', 'Where requests come from', table(ORIGINS), (0, 16, 6, 5), unit='req/s', options={'decimals': 0}, plugin='geo-heatmap', kind='records',
            config={'mode': 'map', 'latitude': 'latitude', 'longitude': 'longitude', 'label': 'label', 'value': 'requests', 'aggregation': 'sum', 'radius': 12, 'maxRecords': 500}),
        widget('edge', 'cache', 'Cache results', CACHE, (6, 16, 6, 5), unit='req/s', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'area', 'maxSeries': 4, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}),
        widget('edge', 'region-latency', 'p95 latency by region', REGION_LATENCY, (0, 21, 12, 4), unit='ms', options={'decimals': 0}, plugin='small-multiples', config={'maxSeries': 6, 'columns': 6, 'maxPoints': 120}),
        widget('edge', 'request-path', 'Request path', table(PATH), (0, 25, 7, 8), unit='req/s', options={'decimals': 0}, plugin='pipeline-topology', kind='records', config={'source': 'source', 'target': 'target', 'value': 'value', 'status': 'status'}),
        widget('edge', 'transfer', 'Transfer by content', table(TRANSFER), (7, 25, 5, 4), unit='GB', options={'decimals': 0}, plugin='record-treemap', kind='records', config={'label': 'content', 'group': 'kind', 'value': 'transfer'}),
        widget('edge', 'pop-load', 'Load by location', POP_LOAD, (7, 29, 5, 4), unit='%', options={'decimals': 0, 'thresholds': BUSY},
            plugin='threshold-gauge', config={'display': 'segmented', 'seriesMode': 'all', 'columns': 1, 'maxSeries': 8, 'segments': 32, 'showThresholds': True, 'showStatus': True}),
        widget('edge', 'pop-health', 'Availability by edge location', POP_HEALTH, (0, 33, 12, 3), type='heatmap', unit='%', options={'decimals': 2, 'showLegend': False,
            'thresholds': [{'value': 0, 'status': 'critical', 'label': 'Down'}, {'value': 95, 'status': 'warning', 'label': 'Degraded'}, {'value': 99.5, 'status': 'ok', 'label': 'Healthy'}]}),
    ]

    variable = {'name': 'service', 'label': 'Service', 'defaultValue': 'checkout', 'options': list(SERVICES)}
    events = kit.marks(kit.saved('events', 'Storefront events', 'Illustrative rushes, releases and incidents of one service, drawn from the schedules its sample series react to.',
        table(EVENTS, service='@@service@@'), [('service', 'checkout')]))
    incidents = kit.marks(kit.saved('incidents', 'Storefront major incidents', 'Illustrative major incidents of one service, drawn from the schedule its sample series react to.',
        table(MAJOR, service='@@service@@'), [('service', 'checkout')]))
    note = 'Illustrative data for a synthetic online shop. '
    boards = [
        ('service', BOARD['service'], 'Service health', note + 'One service over a day: traffic, errors, latency, scaling, its objective and its dependencies. Rushes, releases and incidents mark the charts.', '24h', [variable], events, service),
        ('reliability', BOARD['reliability'], 'Reliability', note + 'Thirty days: burn rate, objectives, the state of each service, incidents and releases.', '30d', [{**variable, 'defaultValue': 'payments'}], incidents, reliability),
        ('edge', BOARD['edge'], 'Edge and traffic', note + 'The edge network: traffic in both directions, top destinations, request outcomes, risk by source and where requests come from.', '6h', None, None, edge_board),
    ]
    entry = kit.entry('Storefront', 'Three dashboards for a synthetic online shop: one service, reliability over thirty days and the edge network. Their sample series follow the day and the week, and a rush, a release or an incident shows on every chart it touches at the same moment.',
        boards, 'Supplementary synthetic coverage: sample series that follow the absolute time, events shared between series, event markers, an availability objective and the chart types no source dashboard uses. The queries are sample fixture selectors written on the widgets; there is no live provider equivalent.',
        'ui/src/features/insights/repository-examples/storefront.py')
    return entry, kit.fixtures
