"""Domain studies: three dashboards outside web operations, after the widget lab's concept references
(ui/packages/insights/lab/docs/references): grid operations, an inference fleet and market risk.

They show that the same widgets read energy, compute and finance as well as request rates. Every figure is invented, and
so are the places, assets, models and companies: a public demo must not seem to report on a real one. Numbers that one
dashboard shows twice agree: a stat reads the series its chart draws, and parts add up to their total.
generate.py appends the entry this module builds.
"""
from sample_kit import Kit, series, records, bar, segments, badge, trend, history, LINES, history_rows

ID = 'paprika-studies'
BOARD = {name: 'example-' + ID + '-' + name for name in ['grid', 'inference', 'market']}

def build():
    kit = Kit(ID, 'paprika_example_studies_', 'Repository examples/Studies')
    fixture, widget, stat, table = kit.fixture, kit.widget, kit.stat, kit.table
    return kit.entry('Domain studies', 'Three dashboards outside web operations: an electricity grid over a day, a fleet of GPUs serving models, and the risk of an investment portfolio over a month. All of their figures are invented.',
        [grid(kit), inference(kit), market(kit)],
        'Supplementary synthetic coverage of other domains, after the widget lab\'s concept references. Every figure is invented, and so are the places, assets, models and companies; any resemblance to a real one is unintended. The queries are sample fixture selectors written on the widgets; there is no live provider equivalent.',
        'ui/packages/insights/src/repository-examples/studies.py'), kit.fixtures

# --- Grid operations ----------------------------------------------------------------------------------------------------

SUBSTATIONS = [  # name, area, load in MW, share of its rating in use in %. The network and its places are invented.
    ('Harrow Point', 'Capital', 1840, 78), ('Ashby Quay', 'Capital', 420, 64), ('Kellerton', 'Coast', 310, 58), ('Marrin', 'Uplands', 280, 61),
    ('Stonebeck', 'Uplands', 240, 52), ('Tolland', 'Uplands', 190, 47), ('Eastfield', 'Valley', 960, 94), ('Corran Vale', 'Valley', 620, 82),
    ('Wexley', 'Coast', 130, 44), ('Dunmore Flat', 'Far west', 210, 71), ('Redmere', 'Far west', 170, 97), ('Orrin', 'Far west', 95, 38),
    ('Tarn Head', 'Coast', 150, 55), ('Port Aldous', 'Coast', 540, 83), ('Brackwell', 'Valley', 230, 66), ('Sallow', 'Valley', 110, 41),
]
LINES_LOADED = [  # line, flow in MW, thermal limit in MW, state
    ('Eastfield to Harrow Point', 846, 900, 'Near limit'), ('Corran Vale to Harrow Point', 702, 860, 'Normal'), ('Harrow Point to Ashby Quay', 388, 600, 'Normal'), ('Redmere to Wexley', 214, 220, 'Near limit'),
    ('Marrin to Stonebeck', 176, 320, 'Normal'), ('Port Aldous to Tarn Head', 412, 500, 'Normal'), ('Stonebeck to Tolland', 141, 300, 'Normal'), ('Orrin to Redmere', 58, 180, 'Normal'), ('Kellerton to Tarn Head', 96, 260, 'Normal'), ('Sallow to Valley hub', 74, 200, 'Normal'),
]

def grid(kit):
    fixture, widget, stat, table = kit.fixture, kit.widget, kit.stat, kit.table
    # Demand rises through the afternoon to an evening peak; solar is a bell around midday, and gas fills the evening.
    demand = dict(profile='traffic', night=.62, phase=2.5, incident=0, group='grid/demand')
    DEMAND = fixture('grid_demand', series=[
        series('Observed', {'series': 'observed'}, 4900, **demand, amount=.035, jitter=.012),
        series('Forecast', {'series': 'forecast'}, 4900, **demand, amount=0, jitter=0)])
    MIX = fixture('grid_generation', series=[
        series('Solar', {'source': 'solar'}, 1650, profile='bell', center=12.6, width=3.1, amount=.4, jitter=.05, incident=0),
        series('Wind', {'source': 'wind'}, 1150, profile='walk', amount=.5, jitter=.04, incident=0),
        series('Hydro', {'source': 'hydro'}, 800, profile='walk', amount=.14, jitter=.01, incident=0),
        series('Gas', {'source': 'gas'}, 2300, profile='traffic', night=.3, phase=5.5, amount=.12, jitter=.03, incident=0),
        series('Imports', {'source': 'imports'}, 400, profile='walk', amount=.6, jitter=.05, incident=0)])
    BATTERY = fixture('grid_battery', series=[
        series('Charge', {'direction': 'charge'}, 320, profile='bell', center=12.3, width=2.2, amount=.25, jitter=.06, incident=0),
        series('Discharge', {'direction': 'discharge'}, 380, profile='bell', center=19.2, width=1.7, amount=.15, jitter=.06, incident=0)])
    SUMMARY = fixture('grid_summary', series=[
        series('Demand', {'stat': 'demand'}, 4900, **demand, amount=.035, jitter=.012),
        series('Reserve', {'stat': 'reserve'}, 300, profile='walk', amount=.35, jitter=.05, incident=0),
        series('Frequency', {'stat': 'frequency'}, 50, profile='level', amount=.0005, jitter=.0004, incident=0),
        series('State of charge', {'stat': 'charge'}, 88, profile='bell', center=15.4, width=3.4, amount=.05, jitter=.004, min=21, incident=0)])
    PRICE = fixture('grid_price', series=[series(region, {'region': region}, base, profile='traffic', night=.42, phase=3 + index, amount=.5, jitter=.08, incident=1.5, scenario='grid/price/' + region)
        for index, (region, base) in enumerate([('North', 118), ('South', 131)])])
    assets = ['Eastfield unit 1', 'Eastfield unit 2', 'Corran battery', 'Port Aldous wind farm', 'Dunmore solar farm', 'Redmere link', 'Valley hub', 'Stonebeck link', 'Ashby terminal', 'Orrin solar farm']
    # 2 normal, 1 derated for five hours after a fault, 0 out of service during a long one. The Redmere link is derated all day.
    STATE = fixture('grid_asset_state', series=[series(asset, {'asset': asset}, 1) if asset == 'Redmere link' else
        series(asset, {'asset': asset}, 2, profile='outage', scenario='grid/' + asset, amount=.8, dip=.3, hold=5) for asset in assets])
    NETWORK = fixture('grid_substations', records=records([('substation', 'Substation', 'string'), ('area', 'Area', 'string'), ('load', 'Load', 'number', 'MW'), ('rating', 'Rating in use', 'number', '%')],
        [list(row) for row in SUBSTATIONS]))
    LOADING = fixture('grid_line_loading', records=records([('line', 'Line', 'string'), ('loading', 'Loading', 'number', '%'), ('flow', 'Flow', 'number', 'MW'), ('limit', 'Limit', 'number', 'MW'), ('status', 'State', 'string')],
        [[line, round(100 * flow / limit), flow, limit, status] for line, flow, limit, status in LINES_LOADED]))
    CONSTRAINTS = fixture('grid_constraints', records=records([('seen', 'Seen', 'string'), ('asset', 'Asset or corridor', 'string'), ('kind', 'Kind', 'string'), ('value', 'Value', 'string'), ('status', 'State', 'string')], [
        ['4 min ago', 'Eastfield to Harrow Point', 'Thermal', '846 of 900 MW', 'Binding'], ['12 min ago', 'Redmere to Wexley', 'Thermal', '214 of 220 MW', 'Binding'],
        ['31 min ago', 'Corran battery', 'State of charge', 'Below 25% by 21:10', 'Forecast'], ['48 min ago', 'Valley hub', 'Voltage', '218 of 220 kV', 'Cleared'],
        ['1 h ago', 'Redmere link', 'Outage', 'Derated to 60%', 'Active'], ['2 h ago', 'Dunmore solar farm', 'Ramp rate', '38 MW a minute', 'Cleared'], ['3 h ago', 'Ashby terminal', 'Ramp rate', '22 MW a minute', 'Cleared']]))
    states = [{'value': 0, 'status': 'critical', 'label': 'Outage'}, {'value': 1, 'status': 'warning', 'label': 'Derated'}, {'value': 2, 'status': 'ok', 'label': 'Normal'}]
    state = badge('status', Normal='ok', Near_limit='warning', Constrained='warning', Derated='warning', Binding='critical', Active='critical', Forecast='info', Cleared='ok')
    widgets = [
        stat('grid', 'demand', 'Demand', SUMMARY + '{stat="demand"}', 0, 'MW', compare={'window': '1d'}),
        # The same series the generation mix draws, so the two agree.
        stat('grid', 'solar', 'Solar output', MIX + '{source="solar"}', 1, 'MW', compare={'window': '1d'}),
        stat('grid', 'reserve', 'Reserve', SUMMARY + '{stat="reserve"}', 2, 'MW', thresholds=[{'value': 0, 'status': 'critical', 'label': 'Short'}, {'value': 180, 'status': 'warning', 'label': 'Thin'}, {'value': 260, 'status': 'ok', 'label': 'Covered'}]),
        stat('grid', 'frequency', 'Frequency', SUMMARY + '{stat="frequency"}', 3, 'Hz', 2),
        widget('grid', 'mix', 'Generation mix', MIX, (0, 2, 7, 5), unit='MW', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'area', 'maxSeries': 5, 'maxPoints': 240, 'legendDisplay': 'table', 'legendPosition': 'right'}, description='Solar carries the middle of the day; gas and imports fill the evening.'),
        widget('grid', 'battery', 'Battery charge and discharge', BATTERY, (7, 2, 5, 5), unit='MW', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='directional-traffic',
            config={'directionLabel': 'direction', 'outboundValue': 'discharge', 'symmetricAxis': True, 'maxSeries': 2, 'maxPoints': 240, 'legendDisplay': 'compact', 'legendPosition': 'bottom'},
            description='Charging above zero while solar is plentiful, discharging below into the evening peak.'),
        widget('grid', 'demand-forecast', 'Demand: observed and forecast', DEMAND, (0, 7, 7, 5), unit='MW', options={**LINES, 'decimals': 0}),
        widget('grid', 'network', 'Load by substation', table(NETWORK), (7, 7, 5, 5), unit='MW', options={'decimals': 0}, plugin='record-treemap', kind='records',
            config={'label': 'substation', 'group': 'area', 'value': 'load', 'colorField': 'rating', 'colorMin': 30, 'colorMax': 100}, description='Area is the load. Colour is how much of the substation\'s rating is in use.'),
        widget('grid', 'assets', 'Asset state', STATE, (0, 12, 7, 5), options={'decimals': 0, 'thresholds': states}, plugin='status-history', config=history_rows('asset', 10, 120)),
        widget('grid', 'loading', 'Line loading', table(LOADING), (7, 12, 5, 5), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['line', 'loading', 'flow', 'status'], 'pageSize': 10, 'density': 'compact', 'cellStyles': [
                segments('loading', 0, 100, 10, unit='%', thresholds=[{'value': 0, 'status': 'ok', 'label': 'Normal'}, {'value': 80, 'status': 'warning', 'label': 'High'}, {'value': 93, 'status': 'critical', 'label': 'Near limit'}]), state]}),
        widget('grid', 'price', 'Wholesale price by region', PRICE, (0, 17, 5, 4), options={**LINES, 'decimals': 0, 'min': 0, 'yAxisLabel': '$/MWh'}, description='Dollars a megawatt hour. A spike is a region running short.'),
        widget('grid', 'charge', 'Battery state of charge', SUMMARY + '{stat="charge"}', (5, 17, 2, 4), unit='%', options={'decimals': 0, 'min': 0, 'max': 100,
            'thresholds': [{'value': 0, 'status': 'critical', 'label': 'Empty'}, {'value': 25, 'status': 'warning', 'label': 'Low'}, {'value': 45, 'status': 'ok', 'label': 'Ready'}]},
            plugin='threshold-gauge', config={'display': 'radial', 'label': 'Charged'}),
        widget('grid', 'constraints', 'Recent constraints', table(CONSTRAINTS), (7, 17, 5, 4), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['seen', 'asset', 'value', 'status'], 'pageSize': 7, 'density': 'compact', 'cellStyles': [state]}),
    ]
    return ('grid', BOARD['grid'], 'Grid operations', 'Illustrative data for an invented electricity network. A day of demand against forecast, the generation mix, the battery, the state of each asset and the lines near their limits.', '24h', None, None, widgets)

# --- Inference fleet ----------------------------------------------------------------------------------------------------

# model: (pool, GPUs in use, GPUs allotted, requests a second at the peak, median time to first token in ms, cost in dollars for a million tokens)
MODELS = {'atlas-70b': ('general', 42, 48, 28300, 180, .70), 'ember-22b': ('general', 28, 32, 14900, 110, .50), 'pico-3b': ('low latency', 15, 16, 7400, 52, .20),
          'vesper-7b': ('cost optimised', 12, 16, 3900, 74, .10), 'quill-72b': ('general', 20, 24, 2600, 240, .90), 'lumen-mini': ('low latency', 11, 16, 1100, 44, .25)}
TTFT_BUCKETS = [25, 50, 100, 200, 400, 800, 1600, 3200]

def inference(kit):
    fixture, widget, stat, table = kit.fixture, kit.widget, kit.stat, kit.table
    site = 'inference'
    # One scenario for the whole fleet, so the incidents and releases the markers list are the ones every chart reacts
    # to. A model or a zone differs in how hard an incident hits it.
    fleet = dict(scenario='inference/fleet', site=site)
    TOTAL = sum(peak for _, _, _, peak, _, _ in MODELS.values())
    # The regions share the total's movement, so they add up to it at every moment.
    requests = dict(profile='traffic', night=.45, jitter=.05, group='inference/requests', **fleet)
    hit = {'atlas-70b': 1, 'ember-22b': .6, 'pico-3b': .4, 'vesper-7b': .5, 'quill-72b': 1.6, 'lumen-mini': .3}
    SUMMARY = fixture('inference_summary', series=[
        series('Requests', {'stat': 'requests'}, TOTAL, **requests),
        series('Output tokens', {'stat': 'tokens'}, TOTAL * 62 / 1e6, profile='traffic', night=.45, jitter=.06, group='inference/tokens', **fleet),
        series('p95 time to first token', {'stat': 'ttft'}, 96, profile='quantile', q=.95, spread=.5, group='inference/ttft', **fleet),
        series('GPUs busy', {'stat': 'busy'}, 62, profile='saturation', max=100, jitter=.02, **fleet)])
    gpus, racks, state = [], [], 0x2545f491
    for zone in 'ABC':
        for rack in range(1, 7):
            state = (state * 1103515245 + 12345) % 2**31
            level, name = 34 + 50 * (state / 2**31), 'Zone %s · rack %d' % (zone, rack)
            # A rack follows the fleet's rushes; an incident hits zone A hardest. Two racks sit nearly idle.
            racks.append(series(name, {'rack': name, 'zone': zone}, 9 if (zone, rack) in [('B', 5), ('C', 3)] else level, profile='saturation', max=100, amount=.22, jitter=.04, incident={'A': .7, 'B': .15, 'C': .35}[zone], **fleet))
            for slot in range(1, 9):
                state = (state * 1103515245 + 12345) % 2**31
                draw, gpu = state / 2**31, '%s · gpu %d' % (name, slot)
                # The latest reading of each GPU: most work near their rack's level, a few sit idle, and a few report nothing.
                gpus.append({'name': gpu, 'labels': {'gpu': gpu, 'zone': zone}, 'base': None} if draw < .03 else series(gpu, {'gpu': gpu, 'zone': zone}, round(min(100, max(2, level - 30 + 75 * draw)))))
    GPUS = fixture('inference_gpu_utilisation', series=gpus)
    RACKS = fixture('inference_rack_utilisation', series=racks)
    # Each model's share of the requests, on the total's own movement, so the shares add up to it.
    MODEL_REQUESTS = fixture('inference_model_requests', series=[series(model, {'model': model}, peak, **requests) for model, (_, _, _, peak, _, _) in MODELS.items()])
    tokens, queue, ttft, buckets = [], [], [], []
    for index, (model, (pool, used, allotted, peak, median, cost)) in enumerate(MODELS.items()):
        queue.append(series(model, {'model': model}, 40 + 180 * (peak / 28300), profile='queue', period=600, incident=hit[model], **fleet))
        ttft.append(series(model, {'model': model}, median, profile='quantile', q=.95, spread=.45, group='inference/ttft/' + model, incident=2.5 * hit[model], **fleet))
    for bound in TTFT_BUCKETS + [None]:
        label = '+Inf' if bound is None else str(bound)
        buckets.append(series('≤ ' + label + ' ms' if bound else 'All requests', {'le': label}, TOTAL, profile='histogram', median=96, spread=.75, group='inference/ttft', **fleet, **({'le': bound} if bound else {})))
    # The three largest models and the rest: a legend of four reads at any width, and the bands still add up to the total.
    largest = list(MODELS)[:3]
    for name, peak in [(model, MODELS[model][3]) for model in largest] + [('other models', sum(values[3] for model, values in MODELS.items() if model not in largest))]:
        tokens.append(series(name, {'model': name}, peak * 62 / 1000, profile='traffic', night=.45, jitter=.07, incident=-.3 * hit.get(name, .8), **fleet))
    TOKENS = fixture('inference_tokens', series=tokens)
    QUEUE = fixture('inference_queue', series=queue)
    TTFT = fixture('inference_ttft', series=ttft)
    BUCKET = fixture('inference_ttft_bucket', series=buckets)
    TEMPERATURE = fixture('inference_temperature', series=[series('Zone ' + zone, {'zone': zone}, base, profile='saturation', max=95, amount=.05, surge=.35, **fleet) for zone, base in [('A', 61), ('B', 66), ('C', 57)]]
        + [series(name, {'zone': name}, base, profile='saturation', max=95, amount=.05, surge=.35, **fleet) for name, base in [('Cold aisle', 34), ('Hot aisle', 79)]])
    regions = [('us-east', 22600), ('us-west', 17100), ('eu-central', 11800), ('ap-south', 6700)]
    assert sum(volume for _, volume in regions) == TOTAL
    REGIONS = fixture('inference_regions', series=[series(region, {'region': region}, volume, **requests) for region, volume in regions])
    # What the router takes in it hands on, and each model answers or rejects all it was given.
    rejected = {'atlas-70b': 310, 'quill-72b': 420}
    ROUTING = fixture('inference_routing', records=records([('source', 'From', 'string'), ('target', 'To', 'string'), ('value', 'Requests', 'number', 'req/s'), ('status', 'State', 'string')],
        [[region, 'router', volume, 'Healthy'] for region, volume in regions]
        + [['router', model, peak, 'Degraded' if model == 'quill-72b' else 'Healthy'] for model, (_, _, _, peak, _, _) in MODELS.items()]
        + [[model, 'answered', peak - rejected.get(model, 0), 'Healthy'] for model, (_, _, _, peak, _, _) in MODELS.items()]
        + [[model, 'rejected', count, 'Degraded' if model == 'quill-72b' else 'Healthy'] for model, count in rejected.items()]))
    WORKLOADS = fixture('inference_workloads', records=records([('model', 'Model', 'string'), ('pool', 'Pool', 'string'), ('gpus', 'GPUs', 'string'), ('allotted', 'Allotted in use', 'number', '%'), ('queue', 'Queue', 'number'),
        ('ttft', 'p95 first token', 'number', 'ms'), ('tokens', 'Tokens', 'number', 'K/s'), ('cost', 'Cost per million', 'string'), ('trend', 'First token, last day', 'string'), ('status', 'State', 'string')],
        [[model, pool, '%d of %d' % (used, allotted), round(100 * used / allotted), round(40 + 180 * peak / 28300), round(median * 2.1), round(peak * 62 / 1000), '$%.2f' % cost, history(index + 11, median * 2.1, .2),
          'Degraded' if model == 'quill-72b' else 'Busy' if used / allotted > .9 else 'Healthy'] for index, (model, (pool, used, allotted, peak, median, cost)) in enumerate(MODELS.items())]))
    EVENTS = fixture('inference_events', incidents={'sources': [{'scenario': 'inference/fleet', 'service': 'fleet'}], 'releases': True, 'site': site})
    marks = kit.marks(kit.saved('inference-events', 'Inference fleet events', 'Illustrative rushes, releases and incidents of the fleet, drawn from the schedules its sample series react to.', table(EVENTS)))
    busy = [{'value': 0, 'status': 'info', 'label': 'Idle'}, {'value': 25, 'status': 'ok', 'label': 'Working'}, {'value': 85, 'status': 'warning', 'label': 'Busy'}, {'value': 96, 'status': 'critical', 'label': 'Saturated'}]
    widgets = [
        stat('inference', 'requests', 'Requests', SUMMARY + '{stat="requests"}', 0, 'req/s', compare={'window': '1d'}),
        stat('inference', 'tokens', 'Output tokens', SUMMARY + '{stat="tokens"}', 1, 'M tok/s', 2, compare={'window': '1d'}),
        stat('inference', 'ttft', 'p95 time to first token', SUMMARY + '{stat="ttft"}', 2, 'ms', compare={'window': '1d', 'good': 'down'},
            thresholds=[{'value': 0, 'status': 'ok', 'label': 'Within objective'}, {'value': 400, 'status': 'warning', 'label': 'Slow'}, {'value': 800, 'status': 'critical', 'label': 'Very slow'}]),
        stat('inference', 'busy', 'GPUs busy', SUMMARY + '{stat="busy"}', 3, '%', thresholds=[{'value': 0, 'status': 'ok', 'label': 'Headroom'}, {'value': 85, 'status': 'warning', 'label': 'Tight'}, {'value': 95, 'status': 'critical', 'label': 'Full'}]),
        widget('inference', 'racks', 'GPU utilisation by rack', RACKS, (0, 2, 7, 8), options={'decimals': 0, 'thresholds': busy}, plugin='status-history', config=history_rows('rack', 18, 120),
            description='Eighteen racks in three zones. A rush fills the whole fleet; an incident hits zone A hardest.'),
        widget('inference', 'ttft-distribution', 'Time to first token', BUCKET, (7, 2, 5, 5), unit='ms', options={'decimals': 0, 'showLegend': True}, plugin='distribution-heatmap',
            config={'bucketLabel': 'le', 'bucketUnit': 'ms', 'densityUnit': 'req/s', 'colorScale': 'linear', 'maxBuckets': 9, 'maxColumns': 72}, description='The whole distribution, not one percentile. A rush stretches the tail upward.'),
        widget('inference', 'gpus', 'GPUs now', GPUS, (0, 10, 12, 2), unit='%', options={'decimals': 0, 'showLegend': True, 'thresholds': busy}, plugin='status-grid', config={'maxSeries': 144}),
        widget('inference', 'tokens-by-model', 'Output tokens by model', TOKENS, (0, 12, 7, 5), unit='K/s', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'area', 'maxSeries': 4, 'maxPoints': 240, 'legendDisplay': 'table', 'legendPosition': 'right'}, description='Thousands of tokens a second.'),
        widget('inference', 'queue', 'Queue depth, busiest models', QUEUE + '{model=~"atlas-70b|ember-22b|pico-3b"}', (7, 12, 5, 5), unit='requests', options={**LINES, 'decimals': 0, 'min': 0},
            description='Requests wait when a rush outruns the fleet, and drain once it catches up.'),
        widget('inference', 'ttft-by-model', 'p95 time to first token by model', TTFT, (0, 17, 12, 4), unit='ms', options={'decimals': 0}, plugin='small-multiples', config={'maxSeries': 6, 'columns': 6, 'maxPoints': 120}),
        widget('inference', 'routing', 'Request routing', table(ROUTING), (0, 21, 8, 9), unit='req/s', options={'decimals': 0}, plugin='pipeline-topology', kind='records', config={'source': 'source', 'target': 'target', 'value': 'value', 'status': 'status'}),
        widget('inference', 'temperature', 'GPU temperature by zone', TEMPERATURE, (7, 7, 5, 3), unit='°C', options={'decimals': 0, 'min': 30, 'max': 95,
            'thresholds': [{'value': 30, 'status': 'ok', 'label': 'Cool'}, {'value': 78, 'status': 'warning', 'label': 'Warm'}, {'value': 88, 'status': 'critical', 'label': 'Throttling'}]},
            plugin='threshold-gauge', config={'display': 'segmented', 'seriesMode': 'all', 'columns': 1, 'maxSeries': 5, 'segments': 32, 'showThresholds': True, 'showStatus': True}),
        widget('inference', 'regions', 'Requests by region', REGIONS, (8, 21, 4, 5), type='bar', unit='req/s', options={'decimals': 0, 'showValues': True}),
        widget('inference', 'models', 'Requests by model', MODEL_REQUESTS, (8, 26, 4, 4), unit='req/s', options={'decimals': 0, 'showLegend': True}, plugin='pie', config={}),
        widget('inference', 'workloads', 'Model workloads', table(WORKLOADS), (0, 30, 12, 4), plugin='record-table', kind='records', options={'decimals': 0},
            config={'columns': ['model', 'pool', 'gpus', 'allotted', 'queue', 'ttft', 'trend', 'tokens', 'cost', 'status'], 'pageSize': 6, 'density': 'compact', 'cellStyles': [
                bar('allotted', 0, 100, unit='%'), trend('trend'), badge('status', Healthy='ok', Busy='warning', Degraded='critical')]}),
    ]
    return ('inference', BOARD['inference'], 'Inference fleet', 'Illustrative data for a fleet of GPUs serving six language models. Utilisation, the time to first token, queues, routing and each model\'s workload. Rushes, releases and incidents mark the charts.', '6h', None, marks, widgets)

# --- Market risk --------------------------------------------------------------------------------------------------------

HOLDINGS = [  # company, sector, value in thousands of dollars, change over a day in %. The companies are invented, and have no tickers.
    ('Varnholt Semiconductor', 'Technology', 2840, 1.2), ('Quellwick Software', 'Technology', 1910, .6), ('Tessaly Networks', 'Technology', 1290, 1.9), ('Ombrell Cloud', 'Technology', 980, -.8),
    ('Dunmere Bank', 'Financials', 1640, .4), ('Kestrow Insurance', 'Financials', 1120, -.6), ('Halvane Capital', 'Financials', 870, .9),
    ('Alderwyn Health', 'Healthcare', 1480, -1.1), ('Corvane Pharma', 'Healthcare', 910, .3), ('Mirefield Labs', 'Healthcare', 540, 2.4),
    ('Thornbeck Industrial', 'Industrials', 1230, -.4), ('Rookhaven Freight', 'Industrials', 760, -1.6),
    ('Solmarch Energy', 'Energy', 1340, 2.1), ('Pethra Resources', 'Energy', 690, -2.3),
    ('Finchgold Retail', 'Consumer', 880, .2), ('Harrowmeal Foods', 'Consumer', 610, -.3),
]
# What else the portfolio holds, in millions of dollars, with the share of each that sells within a day, a week, a month, a quarter and later.
OTHER = {'Cash and equivalents': (2.11, [1, 0, 0, 0, 0]), 'Government bonds': (1.5, [.5, .4, .1, 0, 0]), 'Corporate credit': (1.5, [.1, .35, .35, .2, 0]), 'Private holdings': (.6, [0, 0, .1, .3, .6])}
EQUITY_LADDER = [.62, .3, .08, 0, 0]
SECTORS = ['Technology', 'Financials', 'Healthcare', 'Industrials', 'Energy', 'Consumer']
ASSETS = ['Equities', 'Rates', 'Credit', 'Metals', 'Currency', 'Volatility']

def market(kit):
    fixture, widget, stat, table = kit.fixture, kit.widget, kit.stat, kit.table
    equities = sum(value for _, _, value, _ in HOLDINGS) / 1000
    # The net asset value is the listed equities and everything else; weights and the liquidity ladder are shares of it.
    kinds = {'Cash and equivalents': OTHER['Cash and equivalents'], 'Listed equities': (equities, EQUITY_LADDER), **{kind: OTHER[kind] for kind in list(OTHER)[1:]}}
    nav = sum(amount for amount, _ in kinds.values())
    week = 100 * sum(amount * (shares[0] + shares[1]) for amount, shares in kinds.values()) / nav
    SUMMARY = fixture('market_summary', series=[
        series('Net asset value', {'stat': 'nav'}, nav, profile='price', amount=.06, group='market/portfolio'),
        series('Annualised volatility', {'stat': 'volatility'}, 11.8, profile='walk', amount=.3, jitter=.02),
        series('Value at risk', {'stat': 'var'}, 412, profile='price', amount=.2, jitter=.01),
        series('Liquid within a week', {'stat': 'liquidity'}, week, profile='walk', amount=.03, jitter=.003, max=100)])
    RETURNS = fixture('market_returns', series=[
        series('Portfolio', {'series': 'portfolio'}, 100, profile='price', amount=.1, jitter=.003, group='market/portfolio'),
        series('Benchmark', {'series': 'benchmark'}, 100, profile='price', amount=.06, jitter=.002)])
    # A drawdown is zero at a new high and negative below it.
    DRAWDOWN = fixture('market_drawdown', series=[series('Portfolio', {'series': 'portfolio'}, -2.6, profile='walk', amount=1.2, jitter=.04, max=0)])
    VOLUME = fixture('market_volume', series=[series(sector, {'sector': sector}, sum(value for _, held, value, _ in HOLDINGS if held == sector) / 90, profile='walk', amount=1.3, jitter=.25) for sector in SECTORS])
    CONTRIBUTION = fixture('market_contribution', series=[series(sector, {'sector': sector}, base) for sector, base in zip(SECTORS, [1.1, .7, -.4, -.2, .5, .3])])
    limit = lambda index: 28 + (index * 13) % 61
    POSITIONS = fixture('market_positions', records=records([('name', 'Company', 'string'), ('sector', 'Sector', 'string'), ('weight', 'Weight', 'number', '%'), ('value', 'Value', 'number', 'K USD'),
        ('change', 'Day change', 'number', '%'), ('pnl', 'Day profit', 'number', 'K USD'), ('trend', '30 days', 'string'), ('limit', 'Limit used', 'number', '%')],
        [[name, sector, round(value / nav / 10, 1), value, change, round(value * change / 100, 1), history(index + 31, 100, .08, 30), limit(index)] for index, (name, sector, value, change) in enumerate(HOLDINGS)]))
    # The treemap reads the same holdings under their short names; its colour is the share of each position's limit in use.
    HELD = fixture('market_holdings', records=records([('holding', 'Holding', 'string'), ('sector', 'Sector', 'string'), ('value', 'Value', 'number', 'K USD'), ('limit', 'Limit used', 'number', '%')],
        [[name.split()[0], sector, value, limit(index)] for index, (name, sector, value, _) in enumerate(HOLDINGS)]))
    CORRELATION = fixture('market_correlation', records=records([('asset', 'Asset', 'string'), ('other', 'Other asset', 'string'), ('correlation', 'Correlation', 'number')],
        [[a, b, 1 if i == j else round(max(-.9, min(.95, .78 - .21 * abs(i - j) - (.9 if 'Volatility' in (a, b) else 0) + (.12 if (i + j) % 3 == 0 else 0))), 2)] for i, a in enumerate(ASSETS) for j, b in enumerate(ASSETS)]))
    ladder = ['Within a day', '1 to 7 days', '7 to 30 days', '30 to 90 days', 'Over 90 days']
    LIQUIDITY = fixture('market_liquidity', records=records([('bucket', 'Time to sell', 'string'), ('kind', 'Holding', 'string'), ('value', 'Value', 'number', 'M USD')],
        [[bucket, kind, round(amount * share, 2)] for kind, (amount, shares) in kinds.items() for bucket, share in zip(ladder, shares) if share]))
    move = [{'value': -100, 'status': 'critical', 'label': 'Down'}, {'value': 0, 'status': 'ok', 'label': 'Up'}]
    widgets = [
        stat('market', 'nav', 'Net asset value', SUMMARY + '{stat="nav"}', 0, 'M USD', 2, compare={'window': '7d'}),
        stat('market', 'volatility', 'Annualised volatility', SUMMARY + '{stat="volatility"}', 1, '%', 1, compare={'window': '7d', 'good': 'down'}),
        stat('market', 'var', 'Value at risk, one day', SUMMARY + '{stat="var"}', 2, 'K USD', compare={'window': '7d', 'good': 'down'}),
        stat('market', 'liquidity', 'Liquid within a week', SUMMARY + '{stat="liquidity"}', 3, '%', 1, thresholds=[{'value': 0, 'status': 'critical', 'label': 'Illiquid'}, {'value': 70, 'status': 'warning', 'label': 'Thin'}, {'value': 85, 'status': 'ok', 'label': 'Liquid'}]),
        widget('market', 'holdings', 'Holdings by sector', table(HELD), (0, 2, 6, 7), unit='K USD', options={'decimals': 0}, plugin='record-treemap', kind='records',
            config={'label': 'holding', 'group': 'sector', 'value': 'value', 'colorField': 'limit', 'colorMin': 20, 'colorMax': 100}, description='Area is the value held. Colour is the share of the position\'s limit in use.'),
        widget('market', 'returns', 'Portfolio against its benchmark', RETURNS, (6, 2, 6, 4), unit='', options={**LINES, 'decimals': 1, 'referenceLines': [{'value': 100, 'label': 'Start of the year'}]}, description='Both indexed to 100 at the start of the year.'),
        widget('market', 'drawdown', 'Drawdown', DRAWDOWN, (6, 6, 6, 3), unit='%', options={'decimals': 1, 'max': 0, 'display': 'area', 'showGrid': True}),
        widget('market', 'contribution', 'Contribution to return by sector', CONTRIBUTION, (0, 9, 3, 5), type='heatmap', unit='%', options={'decimals': 1, 'showLegend': False,
            'thresholds': [{'value': -100, 'status': 'critical', 'label': 'Took away'}, {'value': 0, 'status': 'ok', 'label': 'Added'}]}),
        widget('market', 'correlation', 'Correlation between assets', table(CORRELATION), (3, 9, 5, 5), options={'decimals': 2}, plugin='record-matrix', kind='records', config={'x': 'asset', 'y': 'other', 'value': 'correlation', 'min': -1, 'max': 1}),
        widget('market', 'liquidity-ladder', 'Liquidity ladder', table(LIQUIDITY), (8, 9, 4, 5), unit='M USD', options={'decimals': 1}, plugin='records-bar', kind='records', config={'x': 'bucket', 'y': ['value'], 'group': 'kind'}),
        widget('market', 'positions', 'Positions', table(POSITIONS), (0, 14, 12, 6), plugin='record-table', kind='records', options={'decimals': None},
            config={'columns': ['name', 'sector', 'weight', 'value', 'change', 'pnl', 'trend', 'limit'], 'pageSize': 10, 'density': 'compact', 'cellStyles': [
                bar('weight', 0, 14, unit='%'), {'column': 'change', 'display': 'color-text', 'thresholds': move}, {'column': 'pnl', 'display': 'color-text', 'thresholds': move}, trend('trend'),
                segments('limit', 0, 100, 8, unit='%', thresholds=[{'value': 0, 'status': 'ok', 'label': 'Within limit'}, {'value': 70, 'status': 'warning', 'label': 'Close'}, {'value': 90, 'status': 'critical', 'label': 'At limit'}])]}),
        widget('market', 'volume', 'Traded volume by sector', VOLUME, (0, 20, 12, 4), unit='K USD', options={'decimals': 0, 'showLegend': True, 'showGrid': True}, plugin='stacked-timeseries',
            config={'display': 'bar', 'maxSeries': 6, 'maxPoints': 60, 'legendDisplay': 'compact', 'legendPosition': 'bottom'}),
    ]
    return ('market', BOARD['market'], 'Market risk', 'Illustrative data for an invented investment portfolio over thirty days: holdings, return against a benchmark, drawdown, correlation, liquidity and each position. The companies are invented; any resemblance to a real one is unintended.', '30d', None, None, widgets)
