"""The presentation pass paprika-charts gave the example library: palettes, curves, grids, stat tones and icons, gauge and
cell styles, map and trace views, and a denser grid for four sample dashboards.

generate.py builds every entry as before and then calls apply() on each one; the queries and data stay as they were.
A rule covers a whole family of widgets. The tables below hold the choices that differ from one dashboard or one widget
to the next (a palette, a colour ramp, a label theme). A live dashboard keeps the default paprika palette and lcd gauges.
"""
import re

# Sample dashboards by id: the series palette, the colour ramp of their density widgets and the gauge style of their record tables.
LOOKS = {
    'example-shorted-operations': {'palette': 'paprika'},
    'example-shorted-stealth-scraping': {'palette': 'ocean'},
    'example-shorted-grafana-metrics': {'palette': 'vivid'},
    'example-shorted-postgres-exporter': {'palette': 'ocean'},
    'example-shorted-prometheus-stats': {'palette': 'ember'},
    'example-shorted-per-stock': {'palette': 'paprika'},
    'example-shorted-shorts-overview': {'palette': 'ember'},
    'example-shorted-my-dashboard': {'ramp': 'paprika'},
    'example-shorted-widget-catalog': {'palette': 'vivid', 'ramp': 'plasma'},
    'example-shorted-housing-feature': {'palette': 'ember'},
    'example-shorted-industry-intelligence': {'gauge': 'gradient'},
    'example-uptime-slo': {'gauge': 'gradient'},
    'example-paprika-signal-features': {'palette': 'paprika'},
    'example-paprika-kubernetes-cluster': {'palette': 'ocean', 'ramp': 'ocean'},
    'example-paprika-kubernetes-namespace': {'palette': 'ocean', 'ramp': 'thermal'},
    'example-paprika-kubernetes-workload': {'palette': 'ocean'},
    'example-paprika-storefront-service': {'palette': 'paprika', 'ramp': 'viridis'},
    'example-paprika-storefront-reliability': {'palette': 'ember', 'ramp': 'thermal', 'gauge': 'gradient'},
    'example-paprika-storefront-edge': {'palette': 'ocean', 'ramp': 'plasma', 'gauge': 'gradient'},
    'example-paprika-studies-grid': {'palette': 'forest', 'ramp': 'emerald', 'gauge': 'segments'},
    'example-paprika-studies-inference': {'palette': 'vivid', 'ramp': 'plasma', 'gauge': 'gradient'},
    'example-paprika-studies-market': {'palette': 'ember', 'ramp': 'thermal'},
}
LIVE = {'palette': 'paprika', 'ramp': 'viridis', 'gauge': 'lcd'}

# Choices made for one widget, by widget id: option values, and config values under 'config'.
WIDGETS = {
    'correlation-matrix': {'colorRamp': 'thermal'},
    'market-correlation': {'colorRamp': 'ocean'},
    'traces': {'traceColorMode': 'service'},
    'service-traces': {'traceColorMode': 'duration'},
    'cluster-node-resources': {'resourceLabelTheme': 'badge-pills', 'config': {'labelTheme': 'badge-pills'}},
    'namespace-pod-resources': {'resourceLabelTheme': 'mono-terminal', 'config': {'labelTheme': 'mono-terminal'}},
    'workload-pod-resources': {'resourceLabelTheme': 'accent-ink', 'config': {'labelTheme': 'accent-ink'}},
    'cluster-placement': {'config': {'resource': 'memory', 'groupBy': 'zone', 'colorBy': 'namespace'}},
    # An objective line; it takes no colour of its own, so it draws in the default reference colour, the warning status's.
    'grid-demand-forecast': {'referenceLines': [{'value': 1150, 'label': 'Peak reserve'}]},
    'service-objective': {'sloColors': {'ok': '#15803d', 'warning': '#d97706', 'critical': '#dc2626', 'track': '#e5e7eb'}},
    'reliability-objectives': {'sloColors': {'ok': '#059669', 'warning': '#d97706', 'critical': '#e11d48', 'track': '#e5e7eb'}},
}

# How a metrics table draws its values, by widget id (only tables read this; ids repeat across dashboards).
TABLE_DISPLAY = {'p4-t0': 'lcd-gauge', 'p7-t0': 'gradient-gauge', 'cluster-pod-restarts': 'lcd-gauge', 'namespace-deployments': 'gradient-gauge',
    'workload-restarts': 'lcd-gauge', 'service-endpoint-latency': 'lcd-gauge'}

# Option values by widget family, for the families every dashboard styles alike. They follow the family's palette or
# colour ramp (or a record table's gauge style, or a table's display), in the order paprika-charts wrote them.
MAP = {'mapRegion': 'global', 'mapZoomEnabled': True, 'mapMaxZoom': 6, 'mapShowCountryBorders': True, 'mapShowStateBorders': False, 'mapShowLabels': True}
FAMILIES = {
    'bar': {'barRadius': 4, 'barGap': .2, 'gridStyle': 'dashed', 'showGrid': True},
    'table': {'cellSize': 'compact'},
    'heatmap': {'cellSize': 'compact'},
    'traces': {'traceView': 'waterfall'},
    'pie': {'pieHoverRaise': True, 'pieCallout': True},
    'record-list': {'recordCardStyle': 'featured', 'recordCardMedia': 'auto'},
    'record-table': {'recordSparklineStyle': 'smooth-area', 'recordStatusStyle': 'pill', 'cellSize': 'compact'},
    'record-treemap': {'treemapSizeBy': 'value'},
    'record-matrix': {'cellSize': 'compact'},
    'records-line': {'curve': 'monotone', 'gridStyle': 'dashed', 'lineWidth': 2},
    'records-bar': {'barRadius': 4, 'barGap': .18},
    'status-history': {'cellSize': 'compact'},
    'status-grid': {'cellSize': 'compact', 'maxFields': 3},
    'stacked-timeseries': {'curve': 'monotone', 'gridStyle': 'dashed', 'legendStats': True, 'fillOpacity': .24},
    'directional-traffic': {'curve': 'monotone', 'gridStyle': 'dashed', 'fillOpacity': .2},
    'small-multiples': {'curve': 'monotone', 'gridStyle': 'dotted'},
    'kubernetes-resource-trend': {'curve': 'monotone', 'gridStyle': 'dashed'},
    'kubernetes-throttle-matrix': {'cellSize': 'compact'},
    'pipeline-topology': {'pipelineStyle': 'flow'},
    'connection-map': {'mapStyle': 'radar', **MAP},
    'geo-heatmap': {'mapStyle': 'topo', **MAP},
}
# Families drawn in series colours, and families drawn on a colour ramp.
PALETTED = {'timeseries', 'bar', 'pie', 'records-line', 'records-bar', 'stacked-timeseries', 'directional-traffic', 'small-multiples', 'kubernetes-resource-trend', 'kubernetes-placement'}
RAMPED = {'heatmap', 'record-treemap', 'record-matrix', 'distribution-heatmap', 'incident-calendar', 'kubernetes-throttle-matrix', 'geo-heatmap'}

# A stat's icon names what it reads: a fault or availability takes the shield, a latency the target, pods and net
# figures the network. Any other stat takes the next icon in turn, by its place among the dashboard's stats.
ICONS = [('shield', r'error|block|uptime|alert|not ready|availab|corrupt'), ('target', r'latency|p95'), ('network', r'\bpods?\b|\bnet\b')]
ICON_TURN = ['activity', 'target', 'shield', 'network']
# A change is good when it goes down for errors, failures, blocks, latency, recovery time and anything that counts trouble
# (alerts, issues, warnings, pods and nodes that are not where they should be), and up for everything else.
GOOD_DOWN = r'error|fail|block|latency|recover|alert|critical|warning|not ready|waiting|below desired'

def family(widget): return widget.get('pluginId') or widget['type']

def stat_icon(title, index):
    for icon, pattern in ICONS:
        if re.search(pattern, title.lower()): return icon
    return ICON_TURN[index % len(ICON_TURN)]

def style_stat(widget, index):
    options = widget['options']
    options['showSparkline'] = True
    options['sparklinePlacement'] = 'background'
    # The first stat leads the dashboard in the accent tone.
    options['statTone'] = 'accent' if index == 0 else 'subtle-fill'
    options.setdefault('statIcon', stat_icon(widget['title'], index))
    options.setdefault('compare', {'window': 'previous', 'good': 'down' if re.search(GOOD_DOWN, widget['title'].lower()) else 'up'})

def style_timeseries(widget, index, palette):
    # Charts take turns: an area, then a line, so neighbours read apart.
    area = index % 2 == 0
    widget['options'].update(palette=palette, display='area' if area else 'line', curve='monotone', gridStyle='dashed', showGrid=True, legendStats=True,
        **({'fillOpacity': .16} if area else {}), lineWidth=2)

def lead_stat_rows_of_three(widgets):
    """The one stat leads at full width; the charts follow in rows of three, four rows tall."""
    y = 0
    for widget in widgets:
        if widget['type'] == 'stat':
            widget['layout'].update(x=0, y=0, w=12, h=2)
            y = 2
    charts = [widget for widget in widgets if widget['type'] != 'stat']
    for index, widget in enumerate(charts):
        widget['layout'].update(x=index % 3 * 4, y=y + index // 3 * 4, w=4, h=4)

def rows_of_four(widgets):
    """Rows five tall become four tall."""
    for widget in widgets:
        widget['layout'].update(y=widget['layout']['y'] // 5 * 4, h=4)

LAYOUTS = {
    'example-shorted-postgres-exporter': lead_stat_rows_of_three,
    'example-shorted-prometheus-stats': lead_stat_rows_of_three,
    'example-shorted-housing-feature': rows_of_four,
    'example-shorted-industry-intelligence': rows_of_four,
}

def style_dashboard(dashboard, look):
    palette, ramp, gauge = look.get('palette', 'paprika'), look.get('ramp'), look.get('gauge', 'lcd')
    stats = charts = 0
    for widget in dashboard['widgets']:
        kind, options = family(widget), widget['options']
        if kind == 'stat':
            style_stat(widget, stats); stats += 1
        elif kind == 'timeseries':
            style_timeseries(widget, charts, palette); charts += 1
        if kind in PALETTED and kind != 'timeseries': options['palette'] = palette
        if kind in RAMPED and kind != 'geo-heatmap': options['colorRamp'] = ramp
        if kind == 'record-table': options['recordGaugeMode'] = gauge
        if kind == 'table' and widget['id'] in TABLE_DISPLAY: options['tableDisplay'] = TABLE_DISPLAY[widget['id']]
        options.update(FAMILIES.get(kind, {}))
        if kind == 'geo-heatmap': options['colorRamp'] = ramp
        choice = dict(WIDGETS.get(widget['id'], {}))
        widget.get('config', {}).update(choice.pop('config', {}))
        options.update(choice)
    if dashboard['id'] in LAYOUTS: LAYOUTS[dashboard['id']](dashboard['widgets'])

def apply(entry):
    for dashboard in entry['sample']['dashboards']:
        style_dashboard(dashboard, LOOKS.get(dashboard['id'], {}))
    for dashboard in entry.get('live', {}).get('dashboards', []):
        style_dashboard(dashboard, LIVE)
