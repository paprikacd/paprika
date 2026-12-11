"""Regenerate portable examples from the reviewed, sanitized source inventories.
Run from repository root: python3 ui/packages/insights/src/repository-examples/generate.py
The source repositories are never modified; optional authored static data is snapshotted separately.
"""
import base64
import copy
import gzip
import itertools
import json
import math
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[5]
OUT = Path(__file__).resolve().parent
DOC = ROOT / 'docs/design/insights/repository-examples'
SHORT = json.loads((DOC / 'shorted-sources.json').read_text())
UP = json.loads((DOC / 'uptime-sources.json').read_text())
CATALOG, FIXTURES = [], []
COLORS = ['#53876a', '#2d7ca6', '#bd8439', '#a86386']
PROVIDERS = {
 'shorted-metrics': {'id':'source-shorted-grafana-cloud-prometheus','name':'Shorted production metrics · Grafana Cloud','type':'prometheus','capabilities':['metrics'],'description':'Requires Shorted application telemetry from skunkworq.grafana.net. Verify the application metric names and service labels before importing.'},
 'analysis-grafana': {'id':'source-shorted-analysis-grafana','name':'Shorted local analysis · Grafana metrics','type':'prometheus','capabilities':['metrics'],'description':'Requires the local analysis Grafana scrape at grafana:3000 with job="grafana". A generic ALERTS result does not establish that this Grafana instance is being monitored.'},
 'analysis-postgres': {'id':'source-shorted-analysis-postgres','name':'Shorted local analysis · PostgreSQL exporter','type':'prometheus','capabilities':['metrics'],'description':'Requires postgres_exporter:9187 connected to the Shorted analysis database. Verify the database and instance labels; another application database does not satisfy this source.'},
 'analysis-prometheus': {'id':'source-shorted-analysis-prometheus','name':'Shorted local analysis · Prometheus self-metrics','type':'prometheus','capabilities':['metrics'],'description':'Requires self-metrics from the Prometheus server serving the Shorted local analysis stack. Configure its self-scrape and verify the instance before importing.'},
 'postgresql': {'id':'source-shorted-postgresql','name':'Shorted source PostgreSQL','type':'postgresql','capabilities':['metrics','records']},
 'shorted': {'id':'source-shorted-api','name':'Shorted application API','type':'shorted','capabilities':['metrics','records']},
 'uptime': {'id':'source-uptime-api','name':'Uptime organization API','type':'uptime','capabilities':['metrics','records']},
}
GRAFANA_METRIC_SOURCES = {
 'shorted-operations': 'shorted-metrics',
 'shorted-stealth-scraping': 'shorted-metrics',
 'shorted-grafana-metrics': 'analysis-grafana',
 'shorted-postgres-exporter': 'analysis-postgres',
 'shorted-prometheus-stats': 'analysis-prometheus',
}

# Grafana colours name a meaning, not a hue: the adapter maps each colour to a semantic status so the
# dashboard keeps its meaning across themes. Unknown colours fail the build rather than guessing.
GRAFANA_STATUS = {'green':'ok','blue':'info','yellow':'warning','orange':'warning','red':'critical',
 'rgba(50, 172, 45, 0.97)':'ok','rgb(234, 245, 234)':'ok','rgb(235, 244, 235)':'ok','rgba(237, 129, 40, 0.89)':'warning','rgba(222, 3, 3, 0.9)':'critical','rgba(245, 54, 54, 0.9)':'critical'}
THRESHOLD_ADAPTATION = 'Grafana threshold colours that the panel displays became statuses: green ok, yellow and orange warning, red critical, blue info. The unvalued base step became a band starting at 0, so breaches start from its status.'
THRESHOLD_NOT_DISPLAYED = 'Grafana threshold steps are not imported: this panel does not display them (time series with thresholds off, or a palette, fixed or continuous colour mode). The source steps remain in the inventory.'
def grafana_shows_thresholds(panel_type, defaults, options):
 # Grafana draws threshold steps only where the panel displays them. A time series draws them when its
 # thresholds style is not off (the default). A stat draws them as colour when colour mode is thresholds and
 # the value colour is not none; gauges and bar gauges draw them in thresholds colour mode. Other steps are
 # kept in the source inventory and are not imported as statuses.
 mode=defaults.get('color',{}).get('mode')
 if panel_type=='timeseries': return defaults.get('custom',{}).get('thresholdsStyle',{}).get('mode','off')!='off'
 if panel_type=='stat': return mode=='thresholds' and options.get('colorMode')!='none'
 if panel_type in ('gauge','bargauge','barchart'): return mode=='thresholds'
 return False
def grafana_thresholds(steps):
 if not steps: return []
 out=[]
 base=steps[0]
 if isinstance(base.get('value'),(int,float)): raise ValueError('Grafana threshold steps must start with a base step')
 out.append({'value':0,'status':GRAFANA_STATUS[base.get('color','')]})
 for st in steps[1:]:
  if not isinstance(st.get('value'),(int,float)): raise ValueError('Grafana threshold step without a value')
  if st['value']<=0: raise ValueError('Grafana threshold at or below the base band')
  out.append({'value':st['value'],'status':GRAFANA_STATUS[st.get('color','')]})
 return out

def slug(s): return re.sub('[^a-z0-9]+','-',str(s).lower()).strip('-')
def compact(v): return json.dumps(v,ensure_ascii=False,separators=(',',':'))
def template(v): return re.sub(r'"@@([a-zA-Z0-9_]+)@@"',r'{{\1}}',compact(v))
def frame(columns, rows):
 return {'columns':[{'key':k,'type':t,**({'unit':u[0]} if u else {})} for k,t,*u in columns], 'rows':rows}
def metric_fixture(key, title, base=20, labels=None, variation=0, trend=0):
 return {'id':key,'metric':'paprika_example_'+key.replace('-','_'),'series':[{'name':title,'labels':labels or {},'base':base,'variation':variation,'trend':trend}]}
# Sample series follow the absolute time (see example-shapes.ts): `shape` names the kind of signal a panel shows.
# Sample hosts sit under .example and name no real site or vendor: the public demo shows them.
SAMPLE_LABELS={
 'rpc_method':['GetTopShorts','GetStock','GetStockData','SearchStocks','GetIndustryTreeMap'],
 'rpc_connect_status_code':['unavailable','deadline_exceeded','not_found','internal'],
 'tier':['anonymous','free','pro'],'reason':['datacenter-ip','headless-browser','bad-user-agent','burst-pattern'],
 'method':['anonymous','session','api-key','oauth'],'http_route':['/','/shorts','/shorts/[code]','/api/search','/dashboards'],
 'sync_job':['asic-shorts','stock-prices','company-metadata','market-data'],'status':['success','failure'],
 'http_host':['exchange.example','market-news.example','quotes.example','search.example'],'stealth_engine':['chromium','curl-impersonate','utls'],
 'logo_source':['og-image','favicon','svg-inline','logo-api'],'logo_format':['svg','png','webp','ico'],
 'status_code':['200','302','404','500'],'state':['normal','pending','alerting'],'handler':['/api/ds/query','/api/dashboards/uid/:uid','/api/search','/api/live/ws','/login','/api/annotations','/api/user','/api/health'],
 'slice':['inner_eval','prepare_time','queue_time','result_sort'],'quantile':['0.5','0.9','0.99'],'version':['11.3.0'],'job':['prometheus','node','cadvisor','grafana','postgres'],
}
# How much of the first series each later one carries, so a chart reads as a ranked family and not as parallel copies.
SAMPLE_SHARES=[1,.58,.37,.24,.16,.11,.08,.06]
def sample_shape(title,unit,expression):
 text=(title+' '+(expression or '')).lower()
 # A SQL panel here charts a stock's short position, which wanders from day to day.
 if re.search(r'\bselect\b',text):return {'profile':'walk','amount':.14}
 # A number of alerts, or a counter read without a rate, is a count: whatever else its name contains.
 if 'alert' in text:return {'profile':'walk','amount':.3,'integer':True,'min':0}
 if re.search(r'_(count|total)\b',text) and not re.search(r'\b(i?rate|increase)\(',text) and 'histogram_quantile' not in text:return {'profile':'walk','amount':.03,'integer':True}
 quantile=re.search(r'histogram_quantile\(\s*(0?\.\d+)',expression or '') or re.search(r'quantile="(0?\.\d+)"',expression or '')
 if quantile:return {'profile':'quantile','q':min(.999,float(quantile.group(1))),'spread':.55}
 if re.search(r'time\(\)\s*-',text):return {'profile':'sawtooth','period':5400,'amount':4}
 # A sum divided by a count is an average duration, however many rates it is written with.
 if re.search(r'_sum\b.*/.*_count\b',text):return {'profile':'latency','amount':.2}
 if re.search(r'error|fail|blocked|deadlock|conflict|missed|corrupt|!="ok"',text):return {'profile':'errors','amount':.6}
 # Batch jobs and crawlers do not follow the working day the way people do.
 if re.search(r'\b(i?rate|increase)\(',text):return {'profile':'traffic','night':.8 if re.search(r'sync|stealth|logo|scrape|tsdb|rule_group|bgwriter|tup_',text) else .34,**({'integer':True} if 'increase(' in text else {})}
 if re.search(r'resident_memory|heap',text):return {'profile':'sawtooth','amount':.28,'period':3300}
 # "ratio" as a word of its own: "duration" is not a ratio.
 if re.search(r'(?<![a-z])ratio(?![a-z])|percent',text) or unit in ['ratio','%']:return {'profile':'level','amount':.012}
 if re.search(r'goroutines|numbackends|open_fds|appenders|chunks|blocks|alerts|connections',text):return {'profile':'walk','amount':.14,'integer':True}
 if re.search(r'duration|latency|seconds',text) or unit in ['s','ms']:return {'profile':'latency'}
 return {'profile':'walk','amount':.14}
def sample_base(title,unit,expression,shape,typ,fallback):
 text=(title+' '+(expression or '')).lower();profile=shape['profile']
 if re.search(r'\bselect\b',text):return round(fallback/6,2) if 'percent' in text else fallback
 if 'alert' in text:return max(2,round(fallback/10))
 if profile=='walk' and shape.get('amount')==.03:return fallback*1200
 # Batch jobs run a few times a day: their counts keep the scale the panel had.
 if re.search(r'sync_|sync job',text) and 'increase(' in text:return fallback
 if profile=='quantile':return {'ms':42,'s':.34}.get(unit,.012)
 if profile=='sawtooth' and 'time()' in text:return .08
 if unit=='ratio':return .02 if profile=='errors' else .95
 if 'virtual_memory' in text:return 1.42e9
 if 'resident_memory' in text:return 3.1e8
 if unit in ['B','bytes'] or 'bytes' in text:return 2.4e9 if 'increase(' in text else 6.2e5
 if profile=='errors':return (38 if '24h' in text else 6) if 'increase(' in text else .35
 if profile=='traffic':return (1.86e6 if '24h' in text else 4200) if 'increase(' in text else 240
 if profile=='latency':return {'ms':85,'s':.42}.get(unit,.9)
 # A share that reads as healthy near 100 keeps that level; any other percentage, such as a short position, is small.
 if profile=='level':return (96.4 if re.search(r'hit|success|availab|uptime',text) else round(fallback/6,2)) if unit=='%' else fallback
 return fallback
def sample_series(scope,key,title,typ,unit,expression,legend,fallback,variables=(),thresholded=False):
 """One named series for each sample value of the panel's first legend label, with a shape that fits its query."""
 shape=sample_shape(title,unit,expression)
 base=sample_base(title,unit,expression,shape,typ,fallback)
 # A single value with status thresholds keeps the level its thresholds were written for.
 if typ=='stat' and thresholded:return [{'name':title,'labels':{},'base':fallback,**({'shape':{'profile':'walk','amount':.07}} if fallback else {})}]
 # Every shaped series of one dashboard shares its site, so a rush shows on all of its charts at once.
 shape={**shape,'site':scope}
 # A label the query pins to a dashboard variable has one value at a time, so it does not make a family.
 labels=[label for label in re.findall(r'\{\{\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\}\}',legend or '') if label not in variables and label in SAMPLE_LABELS and not re.search(label+r'\s*=~?\s*["\']\$',expression or '')]
 if typ=='stat' or not labels:
  if typ=='stat' and base==fallback and shape['profile']=='walk':return [{'name':title,'labels':{},'base':base}]
  # A fixed legend such as "p95" names the line; a chart of one unnamed target keeps the panel's title.
  fixed=re.sub(r'\{\{[^}]*\}\}','',legend or '').replace('/',' ').strip()
  return [{'name':fixed if fixed and typ!='stat' else title,'labels':{},'base':base,'shape':{**shape,'scenario':scope,**({'group':scope+'/'+key.rsplit('-t',1)[0]} if shape['profile']=='quantile' else {})}}]
 label=labels[0];values=SAMPLE_LABELS[label][:4 if typ=='piechart' else 8 if typ=='table-old' else 5]
 static=re.sub(r'\{\{\s*[a-zA-Z_][a-zA-Z0-9_]*\s*\}\}','',legend).replace('/',' ').strip()
 series=[]
 for index,value in enumerate(values):
  item={**shape,'scenario':scope+'/'+value,**({'group':scope+'/'+key.rsplit('-t',1)[0]+'/'+value} if shape['profile']=='quantile' else {})}
  # A slow host or source is slower by a fixed factor; a family of rates is ranked.
  share=(1+.35*index) if shape['profile'] in ['quantile','latency'] else SAMPLE_SHARES[index]
  # A family of quantiles is one distribution: its lines share their movement and never cross.
  if label=='quantile':item={'profile':'quantile','q':min(.999,float(value)),'spread':.55,'scenario':scope,'group':scope+'/'+key.rsplit('-t',1)[0]};share=1
  failing=label=='status' and value=='failure' or label=='status_code' and value in ['404','500'] or label=='state' and value!='normal'
  if failing:item={'profile':'errors','amount':.6,'scenario':scope+'/'+value};share=[.03,.012,.02][index%3]
  series.append({'name':(static+' '+value).strip(),'labels':{label:value},'base':base*share,'shape':item})
 return series

def record_fixture(key, data): return {'id':key,'metric':'paprika_example_'+key.replace('-','_'),'records':data}
def make_entry(source,project='shorted',suffix=''):
 id=source.get('id',source.get('proposedExampleId'))+suffix
 paths=[d['path'] for d in source.get('sourceDocuments',[])] or source.get('sources',[])
 revision=SHORT['repository']['revision'] if project=='shorted' else UP['repository']['revision']
 title=source['title']
 base={'schemaVersion':1,'id':id,'title':title,'description':'Source-derived example; review its source coverage before using live data.','folder':f'Repository examples/{project.title()}','timeRange':'6h','refreshInterval':0,'widgets':[]}
 e={'id':id,'title':title,'project':project,'description':source.get('sourceProperties',{}).get('description',title)[:500],'source':{'revision':revision,'paths':paths},'sample':{'dashboards':[{**copy.deepcopy(base),'id':'example-'+id,'title':title+' · Sample'}],'savedQueries':[]},'live':{'dashboards':[copy.deepcopy(base)],'savedQueries':[]},'liveStatus':'ready','providers':[],'coverage':[],'limitations':[]}
 CATALOG.append(e)
 return e

def variables(e,defs):
 for mode in ['sample','live']:
  e[mode]['dashboards'][0]['variables']=copy.deepcopy(defs)

def coverage(e,key,title,kind,**extra):
 c={'sourceId':str(key),'sourceTitle':title,'sourceType':kind,'sampleWidgetIds':[],'liveWidgetIds':[],'status':'mapped','notes':[],**extra}
 e['coverage'].append(c);return c

def add(e,key,title,kind='metrics',visual='timeseries',unit='',fixture=None,live=None,provider='shorted',params=None,filter_columns=None,config=None,options=None,cov=None,notes=None,live_description=None):
 key=slug(key); wid=key[:72]; qid=(slug(e['id'])+'-'+key)[:70]; params=params or []
 fixture=fixture or metric_fixture(qid,title)
 fixture['id']=qid;fixture['metric']='paprika_example_'+qid.replace('-','_')
 # Parameter fixtures enumerate explicitly named sample options, never evaluate live languages.
 defs={v['name']:v for v in e['sample']['dashboards'][0].get('variables',[])}
 sampleparams=[p for p in params if p['type']=='string']
 if kind=='metrics' and sampleparams:
  combos=list(itertools.product(*[defs.get(p['name'],{}).get('options',[str(p.get('defaultValue',''))])[:10] for p in sampleparams]))[:100]
  original=fixture['series'];fixture['series']=[]
  for n,combo in enumerate(combos):
   for series in original:
    item=copy.deepcopy(series);item['labels'].update(dict(zip([p['name'] for p in sampleparams],combo)))
    item['name']=series['name']+' · '+' / '.join(combo)
    if item['base'] is not None: item['base']*=1+n*.12
    if 'shape' in item:item['shape']={**item['shape'],**{field:item['shape'][field]+'/'+'/'.join(combo) for field in ['scenario','group'] if field in item['shape']}}
    fixture['series'].append(item)
 FIXTURES.append(fixture)
 if kind=='records':
  selector={'fixture':fixture['metric']}
  if filter_columns: selector['filters']={column:'@@'+param+'@@' for param,column in filter_columns.items()}
  if fixture.get('portfolioParameters'):selector['parameters']={param:'@@'+param+'@@' for param in fixture['portfolioParameters'].values()}
  sq=template(selector)
 elif kind=='traces': sq='{ resource.paprika.fixture = '+json.dumps(fixture['metric'])+(' && resource.service.name = {{service}}' if any(p['name']=='service' for p in params) else '')+' }'
 else: sq=fixture['metric']+('{' + ','.join(p['name']+'={{'+p['name']+'}}' for p in sampleparams)+'}' if sampleparams else '')
 for mode,query in [('sample',sq),('live',live)]:
  if query is None: continue
  dest=e[mode]; index=len(dest['dashboards'][0]['widgets']); provider_id={'metrics':'example-prometheus','traces':'example-tempo','records':'example-records'}[kind] if mode=='sample' else PROVIDERS[provider]['id']
  id=('ex-' if mode=='sample' else 'src-')+qid
  bindings=[{'parameter':p['name'],'source':'variable','variable':p['name']} for p in params]
  metadata={'project':e['project'],'sourceRevision':e['source']['revision'],'sourcePath':(e['source']['paths'] or ['Paprika feature coverage'])[0][:256],'sourcePanel':str(cov['sourceId'] if cov else key)[:256],'dataMode':('source-authored static' if e['id']=='shorted-housing-feature' else 'synthetic sample') if mode=='sample' else 'live source'}
  saved={'schemaVersion':1,'id':id,'name':title.strip()[:120],'description':(('Source-authored static values for ' if e['id']=='shorted-housing-feature' else 'Illustrative sample for ') if mode=='sample' else 'Source query for ')+e['title'][:300],'tags':['repository-example',e['project'],mode],'metadata':metadata,'providerId':provider_id,'kind':kind,'query':query.strip()}
  if mode=='live' and live_description:saved['description']=live_description
  if params: saved['parameters']=params
  dest['savedQueries'].append(saved)
  widget={'id':wid,'title':title.strip()[:120],'type':visual,'providerId':provider_id,'query':query.strip(),'queryRef':{'id':id,**({'bindings':bindings} if bindings else {})},'unit':unit[:24],'options':{'showTooltip':True,'decimals':2,**(options or {})},'layout':{'x':(index%2)*6,'y':(index//2)*5,'w':6,'h':5}}
  if visual=='stat':widget['options'].setdefault('showSparkline',True)
  if config is not None:
   widget.update(type='plugin',pluginId=visual,dataKind=kind,config=config)
  dest['dashboards'][0]['widgets'].append(widget)
  if cov:cov[mode+'WidgetIds'].append(wid)
  if mode=='live' and PROVIDERS[provider] not in e['providers']:e['providers'].append(PROVIDERS[provider])
 if cov:
  if live is None:cov['status']='unsupported-live'
  if notes:cov['notes']+=notes
 return wid

def arrange_widgets(widgets):
 x,y,height=0,0,0
 for widget in widgets:
  compact=widget['type']=='stat'
  width,h=(3,3) if compact else (6,5)
  if x+width>12:y+=height;x=0;height=0
  widget['layout']={'x':x,'y':y,'w':width,'h':h}
  x+=width;height=max(height,h)
  if x==12:y+=height;x=0;height=0

# These examples have stat cards beside taller charts, which leave empty cells above a later chart that the
# canvas cannot close (layout.hole). They use filled rows: a row is as tall as its tallest widget, stats stretch
# to it, and a short row widens its last widget when a later widget sits below the empty columns. Other examples
# keep the plain packing, whose gaps the canvas already closes.
FILLED_ROW_EXAMPLES={'shorted-stealth-scraping','shorted-postgres-exporter','shorted-prometheus-stats','uptime-reliability'}
def arrange_filled_widgets(widgets):
 # Rows fill the canvas: a row of stats splits 12 columns evenly, a mixed row widens its last widget to 12,
 # and a short row widens its last widget when a later widget sits below the empty columns or it is the last row.
 rows,row,x=[],[],0
 for widget in widgets:
  width=3 if widget['type']=='stat' else 6
  if x+width>12:rows.append(row);row,x=[],0
  row.append((widget,width));x+=width
 if row:rows.append(row)
 spans=[]
 for row in rows:
  stats_only=all(widget['type']=='stat' for widget,_ in row)
  if stats_only:
   widths=[12//len(row)]*len(row);widths[-1]+=12-sum(widths)
   placed=[];start=0
   for (widget,_),width in zip(row,widths):placed.append([widget,start,width]);start+=width
  else:
   placed=[];start=0
   for widget,width in row:placed.append([widget,start,width]);start+=width
  spans.append((placed,start,stats_only))
 y=0
 for index,(placed,filled,stats_only) in enumerate(spans):
  height=max(3 if widget['type']=='stat' else 5 for widget,_,_ in placed)
  later=[(x,w) for row,_,_ in spans[index+1:] for _,x,w in row]
  is_last=index==len(spans)-1
  if not stats_only and filled<12 and (is_last or any(x<12 and x+w>filled for x,w in later)):placed[-1][2]+=12-filled
  for widget,x,width in placed:
   widget['layout']={'x':x,'y':y,'w':width,'h':height}
  y+=height

# Stat cards that are a KPI band come first, so the charts below them form their own rows.
KPI_FIRST_EXAMPLES={'uptime-reliability'}

def finish(e,history_limit=None):
 if any(provider['type']=='postgresql' for provider in e['providers']):e['limitations'].append('Live PostgreSQL requires a dedicated unprivileged reader role with SELECT on the source tables and verify-full TLS using a CA trusted by the gateway. Provider remapping alone does not provision credentials or trust.')
 if not e['live']['dashboards'][0]['widgets']:
  e.pop('live');e['liveStatus']='unavailable'
 elif any(c['status']=='unsupported-live' for c in e['coverage']): e['liveStatus']='partial'
 for mode in ['sample','live']:
  if mode in e:
   e[mode]['dashboards'][0]['description']=(('Authored historical data. ' if e['id']=='shorted-housing-feature' else 'Illustrative data. ') if mode=='sample' else 'Live provider reads. ')+e['description'][:430]
   if mode=='live' and history_limit:e[mode]['dashboards'][0]['description']=e[mode]['dashboards'][0]['description'][:350].rstrip('. ')+f'. History charts show the latest {history_limit} source observations. Source date filters apply; the dashboard time range does not rewrite this SQL.'
   widgets=e[mode]['dashboards'][0]['widgets']
   if e['id'] in KPI_FIRST_EXAMPLES:widgets.sort(key=lambda w:w['type']!='stat')
   (arrange_filled_widgets if e['id'] in FILLED_ROW_EXAMPLES else arrange_widgets)(widgets)

# All seven Grafana definitions, one saved query for each target including hidden targets.
for src in SHORT['examples'][:7]:
 e=make_entry(src)
 bounded_history=False
 e['limitations']=['Multi-target panels are split into individually inspectable widgets; their source grouping remains in coverage.','Grafana-only row groups, shared cursors, field overrides, reducers, panel links and annotations remain documented in the source inventory. Paprika uses its native latest-sample presentation.']+src.get('notes',[])
 vars=[]
 for v in src['variables']:
  if v['type']=='datasource':continue
  current=v.get('current',{}).get('value')
  options=[str(o['value']) for o in v.get('options',[]) if o.get('value') not in [None,'$__all']]
  if not options: options=['CBA','BHP','ZIP'] if v['name'] in ['stocks','top10shorts'] else ['postgres-demo'] if v['name']=='instance' else ['shorted'] if v['name']=='db' else ['postgres']
  default=options[0]
  vars.append({'name':v['name'],'label':v.get('label',v['name']),'defaultValue':default,'options':options})
  if v.get('multi') or v['type']=='query': e['limitations'].append(f"Variable {v['name']}: explicit single-value control replaces Grafana dynamic/multi-select discovery; original query and options retained in inventory.")
 variables(e,vars)
 for panel in src['panels']:
  ordinal=panel['sourceOrdinal']; title=panel['title']; typ=panel['type'];targets=panel['targets']
  if not targets:
   c=coverage(e,f'panel-{ordinal}',title,typ,sourcePointer=panel['sourcePointer'],status='source-only',notes=['Source row grouping is retained in the inventory.'] if typ=='row' else ['Source has no provider query.'])
   if typ!='row':
    data=frame([('title','string'),('description','string')],[[title,'Source placeholder narrative; no company facts are asserted.' if typ=='text' else 'Source Grafana News plugin. No configured feed was present in the portable definition.']])
    add(e,f'p{ordinal}',title,kind='records',visual='record-list',fixture=record_fixture('x',data),config={'title':'title','body':'description'},cov=c)
   continue
  for ti,target in enumerate(targets):
   key=f'p{ordinal}-t{ti}';expression=target.get('expression');lang=target['language'];ref=target.get('refId') or str(ti+1)
   c=coverage(e,key,title,typ,sourcePointer=target['sourcePointer'],language=lang,**({'sourceQuery':expression} if expression else {}))
   defaults=panel.get('presentation',{}).get('fieldConfig',{}).get('defaults',{})
   unit=defaults.get('unit', (panel.get('presentation',{}).get('yaxes') or [{}])[0].get('format',''))
   legend=target.get('settings',{}).get('legendFormat')
   for override in panel.get('presentation',{}).get('fieldConfig',{}).get('overrides',[]):
    if override.get('matcher',{}).get('id')=='byName' and override['matcher'].get('options')==legend:
     for prop in override.get('properties',[]):
      if prop.get('id')=='unit':unit=prop['value']
   unit={'none':'','short':'','percent':'%','percentunit':'ratio','bytes':'B','decbytes':'B','reqps':'req/s','ops':'ops/s','currencyUSD':'USD'}.get(unit,unit)
   options={'decimals':max(0,min(8,defaults.get('decimals',0 if typ=='stat' and unit=='' else 2) or 0))}
   if typ=='stat':options['showSparkline']=panel.get('presentation',{}).get('options',{}).get('graphMode','none')=='area'
   steps=defaults.get('thresholds',{}).get('steps',[])
   displayed=grafana_shows_thresholds(typ,defaults,panel.get('presentation',{}).get('options',{}))
   thresholds=grafana_thresholds(steps) if displayed else []
   hidden_steps=bool(steps) and not displayed
   if thresholds:options['thresholds']=thresholds[:12]
   visual={'graph':'timeseries','table-old':'table','barchart':'bar','bargauge':'bar','gauge':'threshold-gauge','piechart':'pie'}.get(typ,typ)
   config={} if visual in ['threshold-gauge','pie'] else None
   base=0 if any(t in title.lower() for t in ['corrupt','failed','error','blocked']) else 95 if 'ratio' in title.lower() else 25+ordinal*3+ti
   if unit=='ratio':base=.02 if 'error' in title.lower() else .95
   fixture={'id':key,'metric':'x','series':sample_series(e['id'],key,title,typ,unit,expression,legend,base,[v['name'] for v in vars],bool(thresholds))}
   params=[];live=expression;provider=None;notes=[];live_description=None
   if expression:
    used=[v for v in vars if re.search(r'\$(?:\{)?'+re.escape(v['name'])+r'\b',expression)]
    params=[{'name':v['name'],'type':'string','defaultValue':v['defaultValue']} for v in used]
    if lang=='promql':
     # Every metric template needs an explicit workload provenance; never infer it from protocol.
     provider=GRAFANA_METRIC_SOURCES[src['id']]
     live=expression.replace('$__rate_interval','5m').replace('$__interval','1m')
     if live!=expression:notes.append('Grafana adaptive interval macro is explicitly fixed to 5m/1m; exact source expression retained.')
     for v in used:
      # Replace complete quoted matcher values: saved-query binding emits the quotes safely.
      live=re.sub(r'''(["'])\$'''+re.escape(v['name'])+r'''\1''','{{'+v['name']+'}}',live)
      live=live.replace('${'+v['name']+'}','{{'+v['name']+'}}')
    elif lang=='sql-postgresql':
     provider='postgresql';sql=expression.strip().rstrip(';');sqlparams=[]
     for i,v in enumerate(used):sql=sql.replace('$'+v['name'],'$'+str(i+1));sqlparams.append('@@'+v['name']+'@@')
     projection={'value':'shorted percentage','labels':['metric']} if typ=='bargauge' else {'value':'value','time':'time','labels':['metric']}
     if 'time' in projection:
      # Bound the recent end of source history before the connector's row cap.
      # Keep the source query/filters intact inside the wrapper and restore
      # chronological order for charts after selecting the latest 100 rows.
      sql='SELECT * FROM (\n  SELECT * FROM (\n'+sql+'\n  ) AS source_history\n  ORDER BY "time" DESC NULLS LAST\n  LIMIT 100\n) AS recent_history\nORDER BY "time" ASC NULLS LAST'
      history_note='Live SQL history selects the latest 100 source observations, then orders them chronologically. Source stock/date filters remain intact; full history and dashboard-range filtering are not implied. The exact original SQL is retained in provenance.'
      notes.append(history_note)
      if history_note not in e['limitations']:e['limitations'].append(history_note)
      bounded_history=True
      live_description='Latest 100 source observations for '+e['title']+'. Source stock/date filters apply; the dashboard time range does not rewrite this SQL.'
     live=template({'sql':sql,'parameters':sqlparams,'projection':projection})
     notes.append('Grafana variable lists become one bound PostgreSQL parameter per selected stock; no SQL interpolation. '+('Source calculations and filters are retained.' if 'time' in projection else 'Source query is otherwise retained.'))
    else:raise ValueError(f"Unsupported live query language {lang} in {src['id']}")
   else:
    notes.append('Grafana test-data gauge is explicitly synthetic and has no live provider equivalent.');live=None
   if thresholds:notes.append(THRESHOLD_ADAPTATION)
   if hidden_steps:notes.append(THRESHOLD_NOT_DISPLAYED)
   if len(targets)>1: notes.append(f'Split from source panel {ordinal}, target {ref}; sibling targets retain independent units and queries.')
   if target.get('settings',{}).get('hide'):notes.append('Source target is hidden; exposed here for complete query coverage.')
   if notes:c['status']='adapted'
   add(e,key,title+(f' · {ref}' if len(targets)>1 else ''),visual=visual,unit=unit,fixture=fixture,live=live,provider=provider,params=params,config=config,options=options,cov=c,notes=notes,live_description=live_description)
 finish(e,history_limit=100 if bounded_history else None)

# The checked-in My Dashboard preset and its separate eleven-widget coverage gallery.
def shorted_query(operation,args=None,value=None,time=None,labels=None):
 q={'operation':operation,'args':args or {}}
 if value:q['projection']={'value':value,**({'time':time} if time else {}),**({'labels':labels} if labels else {})}
 return template(q)
STOCKS=['CBA','BHP','CSL','WBC','ANZ']
shortrows=[[s,n,i,v] for s,n,i,v in [('CBA','Commonwealth Bank','Banks',1.24),('BHP','BHP Group','Materials',2.41),('CSL','CSL','Health Care',.84),('WBC','Westpac','Banks',1.72),('ANZ','ANZ Group','Banks',.96)]]
shortframe=frame([('product_code','string'),('name','string'),('industry','string'),('short_position','number','percent')],shortrows)
quotes=frame([('stock_code','string'),('close','number','AUD'),('change','number','AUD'),('change_percent','number','percent')],[[s,v,d,d/v*100] for s,v,d in [('CBA',135.2,1.2),('BHP',43.5,-.45),('CSL',282.5,2.5),('WBC',28.8,.35),('ANZ',29.2,.15)]])
correlations=frame([('stock_code','string'),('other_stock_code','string'),('correlation','number')],[[a,b,1 if a==b else round(.25+(i+j)*.08,2)] for i,a in enumerate(STOCKS[:3]) for j,b in enumerate(STOCKS[:3])])
news=frame([('headline','string'),('summary','string'),('source','string'),('sentiment','string'),('url','string'),('stock_code','string')],[['Illustrative trading update','Fictional sample article for dashboard rendering.','Sample feed','neutral','https://example.com/market-update','CBA'],['Illustrative market briefing','This is sample content, not financial advice or live reporting.','Sample feed','positive','https://example.com/briefing','BHP']])
my=make_entry(SHORT['examples'][7]);variables(my,[{'name':'period','defaultValue':'3M','options':['1M','3M','6M','1Y','2Y']}])
periodparam=[{'name':'period','type':'string','defaultValue':'3M'}]
for idx,p in enumerate(SHORT['examples'][7]['panels']):
 c=coverage(my,p['id'],p['title'],p['type'],sourcePointer=p['sourceSelector'],status='adapted',notes=['Native record view replaces the source component; row sparklines, stock search and nested tooltips remain source-only.'])
 add(my,'top-shorts' if idx==0 else 'industry',p['title'],kind='records',visual='record-table' if idx==0 else 'record-treemap',fixture=record_fixture('x',shortframe if idx==0 else frame([('product_code','string'),('industry','string'),('short_position','number')],[[r[0],r[2],r[3]] for r in shortrows])),live=shorted_query('top_shorts' if idx==0 else 'industry_treemap',{'period':'@@period@@','limit':10}),params=periodparam,config={'columns':['product_code','name','short_position'],'pageSize':10} if idx==0 else {'label':'product_code','group':'industry','value':'short_position'},cov=c)
my['limitations']=['Source period selection is retained for live reads. Sample records are fixed illustrative snapshots and do not imply period-derived calculations.','The treemap uses positive area; percentage-change sign coloring and nested sector layout are not identical to the source.'];finish(my)

src={'id':'shorted-widget-catalog','title':'Shorted widget collection','sourceDocuments':SHORT['examples'][7]['sourceDocuments']}
e=make_entry(src);variables(e,[{'name':'stock','label':'Stock','defaultValue':'CBA','options':STOCKS},{'name':'period','label':'Period','defaultValue':'3M','options':['1M','3M','6M','1Y']},{'name':'shares','label':'Holding shares (sample)','defaultValue':'100','options':['25','50','100']}])
stockparam=[{'name':'stock','type':'string','defaultValue':'CBA'}]
for case in SHORT['productWidgetCoverage']:
 typ=case['type'];title=typ.replace('_',' ').title();c=coverage(e,typ,title,typ,status='adapted',notes=case.get('notes',[])+['Source settings and full feature list remain in shorted-sources.json.'])
 if typ in ['TOP_SHORTS','SCREENER']:
  live=shorted_query('top_shorts' if typ=='TOP_SHORTS' else 'screener',{'limit':10})
  add(e,typ,title,kind='records',visual='record-table',fixture=record_fixture('x',shortframe if typ=='TOP_SHORTS' else frame([('stock_code','string'),('company_name','string'),('industry','string'),('short_pct','number'),('short_pct_change_4w','number')],[[r[0],r[1],r[2],r[3],-.12] for r in shortrows])),live=live,config={'pageSize':10},cov=c,notes=['The native ScreenStocks operation retains four-week change and reports truncated result universes.'] if typ=='SCREENER' else [])
 elif typ=='INDUSTRY_TREEMAP':add(e,typ,title,kind='records',visual='record-treemap',fixture=record_fixture('x',shortframe),live=shorted_query('industry_treemap'),config={'label':'product_code','group':'industry','value':'short_position'},cov=c)
 elif typ in ['STOCK_CHART','TIME_SERIES_ANALYSIS']:
  add(e,typ,title,unit='AUD' if typ=='STOCK_CHART' else '%',fixture=metric_fixture('x',title,135 if typ=='STOCK_CHART' else 1.4,variation=2 if typ=='STOCK_CHART' else .2),live=shorted_query('stock_prices' if typ=='STOCK_CHART' else 'stock_history',{'product_code':'@@stock@@','period':'@@period@@'},'close' if typ=='STOCK_CHART' else 'short_position','timestamp',['stock_code' if typ=='STOCK_CHART' else 'product_code']),params=stockparam+periodparam,cov=c,notes=['Raw source series retained. Normalization, moving averages, oscillators, brush controls and mixed axes are not implemented by this view.'])
 elif typ=='CORRELATION_MATRIX':add(e,typ,title,kind='records',visual='record-matrix',fixture=record_fixture('x',correlations),live=shorted_query('market_correlations',{'stock_codes':STOCKS[:3],'period':'3m'}),config={'x':'stock_code','y':'other_stock_code','value':'correlation','min':-1,'max':1},cov=c)
 elif typ=='NEWS_FEED':add(e,typ,title,kind='records',visual='record-list',fixture=record_fixture('x',news),live=shorted_query('market_news',{'limit':10}),config={'title':'headline','body':'summary','subtitle':'source','status':'sentiment','url':'url'},cov=c)
 elif typ=='PORTFOLIO_SUMMARY':
  data=frame([('stock_code','string'),('shares','number'),('price','number','AUD'),('value','number','AUD'),('day_change','number','AUD')],[[s,qty,p,round(qty*p,2),round(qty*d,2)] for s,qty,p,d in [('CBA',100,135.2,1.2),('BHP',50,43.5,-.45),('CSL',25,282.5,2.5),('WBC',80,28.8,.35),('WOW',40,35.1,.12)]])
  quantities={'CBA':100,'BHP':50,'CSL':25,'WBC':80,'WOW':40}
  holdingparams=[{'name':code.lower()+'_shares','type':'number','defaultValue':quantity} for code,quantity in quantities.items()]
  for mode in ['sample','live']: e[mode]['dashboards'][0]['variables'] += [{'name':p['name'],'label':p['name'].replace('_',' ').upper(),'defaultValue':str(p['defaultValue'])} for p in holdingparams]
  data=frame([('stock_code','string'),('quantity','number'),('close','number','AUD'),('market_value','number','AUD'),('day_change','number','AUD'),('change','number','AUD')],[[s,qty,price,qty*price,qty*change,change] for s,qty,price,change in [('CBA',100,135.2,1.2),('BHP',50,43.5,-.45),('CSL',25,282.5,2.5),('WBC',80,28.8,.35),('WOW',40,35.1,.12)]])
  holdingfixture=record_fixture('x',data);holdingfixture['portfolioParameters']={code:code.lower()+'_shares' for code in quantities}
  add(e,typ,title,kind='records',visual='record-table',fixture=holdingfixture,live=shorted_query('portfolio_positions',{'positions':[{'stock_code':code,'quantity':'@@'+code.lower()+'_shares@@'} for code in quantities]}),params=holdingparams,config={'columns':['stock_code','quantity','close','market_value','day_change'],'pageSize':10},cov=c,notes=['Explicit source default holdings and editable share variables are used with current quotes. No private portfolio is queried. Cost basis can be added in the saved query positions.'])
 elif typ=='SECTOR_PERFORMANCE':
  add(e,typ,title,fixture=metric_fixture('x','Financials',1.2,labels={'sector':'Financials'}),visual='bar',unit='%',live=shorted_query('sector_performance',value='performance',labels=['sector']),cov=c,notes=['Exact source representative baskets use current quote percentage changes; period is not a historical return. A missing constituent yields unknown aggregate rather than a fabricated zero.'])
 else:
  add(e,typ,title,kind='records',visual='record-table',fixture=record_fixture('x',quotes),live=shorted_query('market_quotes',{'stock_codes':STOCKS}),config={'pageSize':10},cov=c,notes=['Current quotes are retained. Add/remove/search and per-row historical sparklines are source controls requiring a separate adaptation.'])
e['limitations']=['This is the source widget catalog coverage collection, not an additional checked-in dashboard preset.','Live records use actual native RPCs; portfolio values derive only from explicit quantities, and sector values use the source representative baskets.'];finish(e)

# Housing static datasets are extracted once with their source revision/hash, not invented telemetry.
e=make_entry(SHORT['examples'][8]);housing=json.loads((OUT/'housing-data.json').read_text())
for p in SHORT['examples'][8]['panels']:
 c=coverage(e,p['id'],p['title'],p['component'],status='adapted',notes=['Source-authored static dataset; live refresh is not applicable to the baked history. Exact scalar values are preserved in this record adaptation.']+p.get('features',[]))
 data=housing[p['id']]
 configs={
 'bank-short-basket':{'x':'date','y':['CBA','WBC','NAB','ANZ']},
 'policy-price':{'x':'year','y':['house_price_index','investor_share'],'rightAxis':['investor_share'],'annotations':[{'x':1985,'label':'CGT introduced + NG quarantined'},{'x':1987,'label':'NG quarantine reversed'},{'x':1999,'label':'50% CGT discount'}]},
 'buying-power':{'x':'year','y':['debt_to_income','price_to_income'],'rightAxis':['price_to_income'],'annotations':[{'x':2014,'label':'APRA investor-credit growth cap'},{'x':2017,'label':'APRA interest-only lending cap'},{'x':2021,'label':'3pp serviceability buffer'}]},
 'borrowing-power':{'x':'rate','y':['aggressive','conservative']},
 'international-corrections':{'x':'year','y':['AUS','JPN','USA','CHN']},
 }
 add(e,p['id'],p['title'],kind='records',visual='records-line',fixture=record_fixture('x',data),config=configs[p['id']],cov=c)
 for suffix,title,config in ([('-percent','Bank short positions (%)',{'x':'date','y':['CBA','WBC','NAB','ANZ']})] if p['id']=='bank-short-basket' else [('-aligned','Housing corrections aligned to peak',{'x':'years_since_peak','y':['AUS','JPN','USA','CHN']})] if p['id']=='international-corrections' else []):
  add(e,p['id']+suffix,title,kind='records',visual='records-line',fixture=record_fixture('x',housing[p['id']+suffix]),config=config,cov=c)
 if p['id']=='policy-price':add(e,'policy-landlords','House prices and negatively geared landlords',kind='records',visual='records-line',fixture=record_fixture('x',data),config={'x':'year','y':['house_price_index','negatively_geared_landlords'],'rightAxis':['negatively_geared_landlords']},cov=c)
 c['status']='source-only';c['notes'].append('Authored static records preserve historical axes and source values. Source toggle alternatives are explicit sibling widgets; scenario slider is an exact precomputed rate curve.')
e['limitations']=['Housing source uses attributed baked histories, not an observability provider. The optional HousingService live tail is not implemented by the Shorted adapter.','Borrowing-power records enumerate the source elasticity model: illustrative scenarios, not forecasts. Historical dates and model constants are not shifted into a recent dashboard time range.'];finish(e)

# Industry source collection. All five channel identities and their actual records stay explicit.
e=make_entry(SHORT['examples'][9]);variables(e,[{'name':'industry','defaultValue':'Banks','options':['Banks','Materials','Health Care']}])
industryparam=[{'name':'industry','type':'string','defaultValue':'Banks'}]
for p in SHORT['examples'][9]['panels']:
 c=coverage(e,p['id'],p['title'],p['component'],status='adapted',notes=['The source channel contains bucket charts, entity rankings, source citations and derived counters. Records retain these fields; source formulas are preserved in inventory.'])
 metric=p.get('controls',[{}])[0].get('default','record_count')
 data=frame([('industry','string'),('signal_kind','string'),('metric_key','string'),('metric_label','string'),('unit','string'),('bucket_label','string'),('bucket_start','timestamp'),('total_value','number'),('record_count','number'),('entity_count','number'),('zero_value_count','number')],[[industry,p['id'],metric,p['title'],p.get('unit',''),year,f'{year[:4]}-07-01T00:00:00Z',value,120,8,2] for industry in ['Banks','Materials','Health Care'] for year,value in [('2022-23',3200000),('2023-24',3500000),('2024-25',3900000)]])
 add(e,p['id'],p['title'],kind='records',visual='record-table',fixture=record_fixture('x',data),live=shorted_query('industry_time_buckets',{'industry':'@@industry@@','signal_kind':p['id'],'metric_key':metric}),params=industryparam,filter_columns={'industry':'industry'},config={'columns':['signal_kind','metric_key','bucket_label','total_value','unit','entity_count'],'pageSize':20},cov=c,notes=['The native industry response is filtered by exact signal_kind and metric_key before row limiting. No SQL or arbitrary field expressions are accepted.'])
# Source attribution is a distinct source collection region, not discarded narrative.
c=coverage(e,'source-attribution','Sources and licences','attribution',status='adapted')
data=frame([('source_key','string'),('display_name','string'),('publisher','string'),('licence','string'),('source_url','string')],[['ato','Illustrative source register','Australian Taxation Office','Consult the source licence','https://www.ato.gov.au/']])
add(e,'sources','Sources and licences',kind='records',visual='record-table',fixture=record_fixture('x',data),live=shorted_query('industry_sources',{'industry':'@@industry@@'}),params=industryparam,config={'pageSize':10},cov=c)
e['limitations']=['Industry filter is shared across all live reads, and each channel selects its source metric. Source-derived counter formulas remain in the inventory; raw bucket values and entity counts are preserved.','Crowding overview uses a different industry profile aggregate; its exact transform is not implemented by this records adapter.'];finish(e)

# Protected admin reads use their own secret and fixed paths; freeform errors/log URLs are excluded.
e=make_entry(SHORT['examples'][10]);variables(e,[{'name':'environment','label':'Environment','defaultValue':'production','options':['production','development',''] }])
for p in SHORT['examples'][10]['panels']:
 c=coverage(e,p['id'],p['title'],p['type'],notes=['Uses adminToken-only fixed GET endpoints. Hostnames, execution IDs, log URIs and backend freeform error messages are intentionally omitted.'])
 op={'fleet-health':'admin_fleet','needs-attention':'admin_issues','jobs-overview':'admin_jobs','market-data-sync':'admin_sync'}[p['id']]
 if op=='admin_fleet':data=frame([('status','string'),('active_jobs','number'),('critical_jobs','number'),('overdue_jobs','number'),('warning_jobs','number'),('retired_jobs','number'),('stale','boolean')],[['degraded',4,0,0,1,1,False]])
 elif op=='admin_sync':data=frame([('run_id','string'),('status','string'),('started_at','timestamp'),('total_duration_seconds','number'),('shorts_records_updated','number'),('prices_records_updated','number'),('environment','string')],[['sample-run','success','2026-10-27T01:00:00Z',42.5,2400,1900,'production'],['sample-dev-run','success','2026-10-27T00:00:00Z',12.5,200,100,'development']])
 else:data=frame([('name','string'),('display_name','string'),('health','string'),('last_run_status','string'),('schedule_human','string'),('duration_seconds','number'),('retired','boolean'),('stale','boolean')],[['sample-sync','Market sync','warning','succeeded','Daily',42.5,False,False]])
 args={'environment':'@@environment@@','limit':20,'exclude_local':True} if op=='admin_sync' else {}
 params=[{'name':'environment','type':'string','defaultValue':'production'}] if op=='admin_sync' else []
 adminfixture=record_fixture('x',data)
 if op=='admin_sync':adminfixture['allFilterValues']={'environment':''}
 add(e,p['id'],p['title'],kind='records',visual='record-table',fixture=adminfixture,live=shorted_query(op,args),params=params,filter_columns={'environment':'environment'} if params else None,config={'pageSize':20},cov=c)
e['limitations']=['Live admin access requires an explicitly supplied adminToken credential; public API tokens are never forwarded to admin routes.','Retired jobs do not degrade fleet health. Stale source data remains visible. Interactive execution, cache flush and privileged log links are excluded.'];finish(e)

# Uptime application dashboards reuse the pinned-organization adapter and its exact scalar columns.
def uq(op,args=None,value=None,labels=None):
 q={'operation':op,'args':args or {}}
 if value:q['projection']={'value':value,**({'labels':labels} if labels else {})}
 return template(q)
for source in UP['primaryDashboards']:
 e=make_entry(source,'uptime');is_slo=source['proposedExampleId']=='uptime-slo';is_overview=source['proposedExampleId']=='uptime-overview'
 if is_slo:variables(e,[{'name':'windowDays','label':'SLO window (days)','defaultValue':'30','options':['7','14','30','60','90']}])
 params=[{'name':'windowDays','type':'number','defaultValue':30}] if is_slo else []
 args={'windowDays':'@@windowDays@@'} if is_slo else {}
 for p in source['panels']:
  k=p['id'];c=coverage(e,k,p['title'],p['type'],notes=[p.get('semantics','')]);value=None;op='overview' if is_overview else 'slo_summary' if is_slo else 'reliability_summary';data=None;visual='stat';config=None;unit=p.get('unit','')[:24]
  if is_overview:
   value={'services':'serviceCount','configured-monitors':'monitorCount','active-alerts':'activeAlertCount','loaded-security-results':'securityResultCount'}.get(k)
   if k=='service-signals':
    op='service_signals';visual='record-table';config={'pageSize':10};data=frame([('serviceId','string'),('serviceName','string'),('availability','string'),('enabledMonitorCount','number'),('responseTimeMs','number'),('securityScore','number'),('securityRisk','string')],[['svc-api','Public API','Healthy',3,84,92,'Low'],['svc-web','Web app','Needs attention',2,410,65,'Medium'],['svc-worker','Worker','Waiting for data',1,None,None,None]])
   elif k=='needs-attention':
    op='alert_events';visual='record-list';config={'title':'alertName','body':'status','subtitle':'triggeredAt'}
    # Five alerts in every state, each with a summary and its p95 impact where it has one.
    data=frame([('alertName','string'),('status','string'),('triggeredAt','timestamp'),('summary','string'),('impactMs','number','ms')],[
     ['Web response latency','ALERT_EVENT_STATUS_TRIGGERED','2026-10-27T01:00:00Z','Origin checkout gateway exceeded 450 ms p95 across eu-west and us-east edge PoPs.',612],
     ['Payment webhook retries','ALERT_EVENT_STATUS_WARNING','2026-10-27T00:42:00Z','Elevated 502 retry queue depth on the payments provider settlement worker pool (18% above baseline).',284],
     ['TLS certificate expiry','ALERT_EVENT_STATUS_WARNING','2026-10-26T22:15:00Z','Edge wildcard certificate for checkout.storefront.example renews in 9 days; ACME check pending.',None],
     ['Read replica replication lag','ALERT_EVENT_STATUS_CRITICAL','2026-10-26T20:05:00Z','Primary-to-replica WAL replay fell 3.8 s behind in ap-southeast during catalog bulk sync.',3810],
     ['Edge cache warm-up complete','ALERT_EVENT_STATUS_RESOLVED','2026-10-26T18:30:00Z','Hit ratio recovered to 98.4% following automated stale-while-revalidate purge.',24]])
    data['columns'][4]={'key':'impactMs','label':'P95 impact','type':'number','unit':'ms'}
  elif is_slo:
   value={'total-services':'serviceCount','average-uptime':'averageUptime','sla-status':'onTrackCount','burn-alerts':'burnAlertCount'}.get(k)
   if not value:
    op='slo';visual='record-table';config={'pageSize':10};data=frame([('serviceId','string'),('serviceName','string'),('uptime','number'),('slaTarget','number'),('errorBudgetPercentage','number'),('errorBudgetRemaining','number'),('burnRate','number'),('burnStatus','string'),('slaBreached','boolean'),('totalChecks','number'),('failedChecks','number')],[['svc-api','Public API',99.97,99.9,70,30,30,'Sustainable',False,10000,3],['svc-web','Web app',99.5,99.9,0,0,300,'Critical',True,10000,50],['svc-worker','Worker',None,99.9,None,None,None,None,None,0,0]])
    c['notes'].append('Native repeated service cards/ranked burn bars become a sortable records table preserving the exact SLO fields. Missing observations stay null.')
  else:
   value={'health-score':'healthScore','critical-issues':'criticalCount','warnings':'warningCount','informational':'infoCount'}.get(k)
   if k=='executive-summary':
    visual='record-list';config={'title':'reportId','body':'summary','subtitle':'periodEnd'};data=frame([('reportId','string'),('summary','string'),('periodEnd','timestamp')],[['Sample report','Illustrative stored reliability summary. One service needs latency investigation.','2026-10-27T00:00:00Z']])
   elif k=='recommendations':
    op='reliability_insights';visual='record-list';config={'title':'title','body':'recommendation','subtitle':'affectedServices','status':'severity'};data=frame([('title','string'),('description','string'),('recommendation','string'),('affectedServices','string'),('severity','string')],[['Investigate latency','Illustrative warning only.','Inspect the slowest requests and their downstream traces.','Web app','warning']])
  if value:
   base=99.73 if value=='averageUptime' else 84 if value=='healthScore' else {'serviceCount':3,'monitorCount':6,'activeAlertCount':1,'securityResultCount':2,'onTrackCount':1,'burnAlertCount':1,'criticalCount':0,'warningCount':1,'infoCount':2}.get(value,1)
   add(e,k,p['title'],visual='threshold-gauge' if k=='health-score' else 'stat',unit='%' if 'Uptime' in p['title'] else '',fixture=metric_fixture('x',p['title'],base),live=uq(op,args,value),provider='uptime',params=params,config={} if k=='health-score' else None,cov=c,options={'decimals':2 if value=='averageUptime' else 0,'showSparkline':False},notes=['Current snapshot only; no historical samples are invented by the live adapter.'])
  else:
   if k=='sla-breaches':data['rows']=[row for row in data['rows'] if row[8] is True]
   add(e,k,p['title'],kind='records',visual=visual,fixture=record_fixture('x',data),live=uq(op,{**args,**({'breachedOnly':True} if k=='sla-breaches' else {})}),provider='uptime',params=params,config=config,cov=c)
 e['limitations']=['Organization membership is fixed by provider configuration. Source controls that mutate or generate data are excluded.']+source.get('limitations',[])
 if is_slo:e['limitations'].append('Live windowDays controls the native SLO read. Fixed sample records illustrate fields, not recalculated service history. SLA-status stat displays on-track count; source exact breach fields remain in the records table.')
 finish(e)

# A separate Paprika feature coverage collection fills capabilities absent from the source definitions.
e=make_entry({'id':'paprika-signal-features','title':'Signal interactions','sources':['ui/packages/insights/src/repository-examples/generate.py']},'uptime');e['project']='paprika';e['source']['revision']='working-tree';e['providers']=[]
variables(e,[{'name':'service','label':'Service','defaultValue':'api','options':['api','worker']}])
params=[{'name':'service','type':'string','defaultValue':'api'}]
for key,title,visual,base,unit in [('requests','Request rate','timeseries',25,'req/s'),('errors','Error ratio','stat',.25,'%'),('latency','Latency','stat',82,'ms'),('states','Service status','status-history',1,'')]:
 c=coverage(e,key,title,'paprika-feature',notes=['Supplemental synthetic capability example, not a cloned source dashboard.'])
 add(e,key,title,visual=visual,unit=unit,fixture=metric_fixture('x',title,base,variation=0 if key=='states' else base*.05),params=params,config={} if visual=='status-history' else None,cov=c,options={'decimals':2,'showSparkline':True,'thresholds':[{'value':0,'status':'critical','label':'Unhealthy'},{'value':1,'status':'ok','label':'Healthy'}]} if key=='states' else {'decimals':2,'showSparkline':True})
f={'id':'x','metric':'paprika_example_x','traces':[{'traceId':'1'*32,'service':'api','operation':'GET /orders','durationMs':82.25,'status':'ok','offsetSeconds':5},{'traceId':'2'*32,'service':'worker','operation':'process job','durationMs':142.75,'status':'error','offsetSeconds':20}]}
c=coverage(e,'traces','Recent traces','paprika-feature');add(e,'traces','Recent traces',kind='traces',visual='traces',fixture=f,cov=c,params=params)
# Saved tooltip reads the hovered service using the same query definition.
widgets=e['sample']['dashboards'][0]['widgets'];latency=next(w for w in widgets if w['id']=='latency');requests=next(w for w in widgets if w['id']=='requests')
requests['options']['tooltipView']={'type':'stat','title':'Service latency','unit':'ms','decimals':2,'showSparkline':True,'source':{'type':'saved','ref':{'id':latency['queryRef']['id'],'bindings':[{'parameter':'service','source':'label','label':'service'}]}}}
e['limitations']=['Supplementary synthetic interaction coverage: shared variables, saved queries, hovered-label tooltip, stat sparklines, decimal precision, status history and traces.'];finish(e)

# A linked Kubernetes explorer on one synthetic cluster. It covers what the source-derived examples cannot: drilldowns
# between dashboards, click-to-filter, variables whose values come from the data, a multi-value variable, and the four
# Kubernetes widgets. One entry holds the three dashboards, so an import keeps their links together. Every aggregate
# below is summed from the pod table, so the cluster, namespace, workload and pod figures agree.
MIB=1024**2;GIB=1024**3
K8S_NODE={'cpu':3,'memory':8*GIB}
K8S_NODES={'node-a':'zone-a','node-b':'zone-b','node-c':'zone-c'}
# namespace, deployment, CPU request / use / limit in cores, memory request / use / limit in MiB, node of each running pod, pods waiting for a node
K8S_WORKLOADS=[
 ('checkout','checkout-api',.5,.38,1,512,430,1024,'abc',0),
 ('checkout','cart',.25,.12,.5,256,190,512,'ab',0),
 ('payments','payments-api',.5,.41,1,512,610,1024,'ab',0),
 ('payments','ledger',1,.72,2,2048,1730,4096,'c',0),
 ('payments','fraud-worker',.5,.48,.5,512,470,512,'ac',0),
 ('catalog','catalog-api',.25,.15,.5,256,210,512,'bc',0),
 ('catalog','search',1,.64,2,2048,1500,4096,'ab',1),
 ('platform','ingress',.25,.21,1,256,170,512,'bc',0),
 ('platform','otel-collector',.2,.11,.5,256,230,512,'abc',0),
]
K8S_SUFFIXES=iter(['4xk2p','7hq9d','m2v8c','z6t4w','b9n3r','q5j7s','k8f2x','d3w6m','p7c4h','v2g9k','t6r5n','x4m8b','h9s3q','c5z7j','n8k2v','w3p6t','g7d4f','j2b9x','r5h8c','s4q6z'])
K8S_RESTARTS={('fraud-worker',0):14,('payments-api',1):2,('ingress',0):1}
# Share of CFS periods throttled. fraud-worker runs at its CPU limit; the rest have headroom.
K8S_THROTTLED={'fraud-worker':.58,'ledger':.12,'payments-api':.07,'search':.04}
K8S_PODS=[]
for namespace,deployment,cpu_request,cpu_use,cpu_limit,memory_request,memory_use,memory_limit,placed,waiting in K8S_WORKLOADS:
 for index,node in enumerate(['node-'+letter for letter in placed]+[None]*waiting):
  running=node is not None
  # Replicas of one deployment do not use exactly the same: spread them a little, so their lines can be told apart.
  cpu_share=[1,.9,1.08][index%3];memory_share=[1,.96,1.03][index%3]
  K8S_PODS.append({'namespace':namespace,'deployment':deployment,'pod':deployment+'-'+next(K8S_SUFFIXES),'node':node,'restarts':K8S_RESTARTS.get((deployment,index),0),
   'cpu-request':cpu_request,'cpu-usage':cpu_use*cpu_share if running else 0,'cpu-limit':cpu_limit,
   'memory-request':memory_request*MIB,'memory-usage':memory_use*memory_share*MIB if running else 0,'memory-limit':memory_limit*MIB})
K8S_RUNNING=[pod for pod in K8S_PODS if pod['node']]
K8S_SIGNALS=['cpu-usage','cpu-request','cpu-limit','memory-usage','memory-request','memory-limit']
def k8s_number(value): return round(value,4) if abs(value)<1000 else round(value)
def k8s_series(name,labels,base,variation=0,trend=0,ripple=0,shape=None): return {'name':name,'labels':labels,'base':k8s_number(base),**({'variation':k8s_number(variation)} if variation else {}),**({'trend':k8s_number(trend)} if trend else {}),**({'ripple':k8s_number(ripple)} if ripple else {}),**({'shape':shape} if shape and base else {})}
def k8s_fixture(key,series):
 metric='paprika_example_kubernetes_'+key
 FIXTURES.append({'id':'paprika-kubernetes-explorer-'+key.replace('_','-'),'metric':metric,'series':series});return metric
def k8s_total(pods,signal): return sum(pod[signal] for pod in pods)
def k8s_pod_labels(pod): return {'namespace':pod['namespace'],'deployment':pod['deployment'],'pod':pod['pod'],**({'node':pod['node']} if pod['node'] else {})}
# Usage moves over the range; requests and limits are settings, so they stay flat. CPU follows the working day and
# memory climbs and falls back; neither passes the limit of its pods.
def k8s_resources(name,labels,pods,signals=K8S_SIGNALS):
 shapes={'cpu-usage':{'profile':'saturation','amount':.16,'incident':0,'max':k8s_number(k8s_total(pods,'cpu-limit'))},
  'memory-usage':{'profile':'sawtooth','amount':.07,'period':4200,'max':k8s_number(k8s_total(pods,'memory-limit'))}}
 return [k8s_series(name,{**labels,'signal':signal},k8s_total(pods,signal),shape=shapes.get(signal)) for signal in signals]
def k8s_groups(key): return list(dict.fromkeys(tuple(pod[field] for field in key) for pod in K8S_PODS))
def k8s_in(pods,**match): return [pod for pod in pods if all(pod[field]==value for field,value in match.items())]

k8s_namespaces=[group[0] for group in k8s_groups(['namespace'])]
k8s_deployments=k8s_groups(['namespace','deployment'])
cpu_allocatable=K8S_NODE['cpu']*len(K8S_NODES)
SUMMARY=k8s_fixture('cluster_summary',[
 k8s_series('Nodes not ready',{'stat':'nodes-not-ready'},0),
 k8s_series('Pods running',{'stat':'pods-running'},len(K8S_RUNNING)),
 k8s_series('Pods waiting for a node',{'stat':'pods-pending'},len(K8S_PODS)-len(K8S_RUNNING)),
 k8s_series('CPU reserved',{'stat':'cpu-reserved'},100*k8s_total(K8S_RUNNING,'cpu-request')/cpu_allocatable)])
NODE_RESOURCES=k8s_fixture('node_resources',[item for node in K8S_NODES for item in k8s_resources(node,{'node':node},k8s_in(K8S_RUNNING,node=node))])
# node-c drops out of Ready for part of the range, so the history has something to show. Its latest sample is ready.
NODE_READY=k8s_fixture('node_ready',[k8s_series(node,{'node':node},1.45 if node=='node-c' else 1,variation=(.6 if math.sin(index)>=0 else -.6) if node=='node-c' else 0) for index,node in enumerate(K8S_NODES)])
NAMESPACE_RESOURCES=k8s_fixture('namespace_resources',[item for namespace in k8s_namespaces for item in
 k8s_resources(namespace,{'namespace':namespace},k8s_in(K8S_RUNNING,namespace=namespace),['cpu-usage','cpu-request','memory-usage','memory-request'])
 +[k8s_series(namespace,{'namespace':namespace,'signal':signal},rate*len(k8s_in(K8S_RUNNING,namespace=namespace)),shape={'profile':'traffic','amount':.3,'incident':0}) for signal,rate in [('network-rx',184000),('network-tx',96000)]]])
NAMESPACE_SUMMARY=k8s_fixture('namespace_summary',[item for namespace in k8s_namespaces for item in [
 k8s_series('Pods running',{'namespace':namespace,'stat':'pods-running'},len(k8s_in(K8S_RUNNING,namespace=namespace))),
 k8s_series('Deployments below desired',{'namespace':namespace,'stat':'deployments-short'},len({pod['deployment'] for pod in k8s_in(K8S_PODS,namespace=namespace) if not pod['node']}))]])
POD_RESOURCES=k8s_fixture('pod_resources',[item for pod in K8S_RUNNING for item in k8s_resources(pod['pod'],k8s_pod_labels(pod),[pod])])
# Placement reads node capacity and pod requests. The cluster scope shows every pod; a namespace scope shows its own.
placement=[]
for scope,pods in [('cluster',K8S_PODS)]+[(namespace,k8s_in(K8S_PODS,namespace=namespace)) for namespace in k8s_namespaces]:
 for node,zone in K8S_NODES.items():
  if not k8s_in(pods,node=node):continue
  for signal,value in [('cpu-allocatable',K8S_NODE['cpu']),('memory-allocatable',K8S_NODE['memory']),('node-ready',1)]:
   placement.append(k8s_series(node,{'scope':scope,'node':node,'zone':zone,'signal':signal},value))
 for pod in pods:
  for signal in ['cpu-request','memory-request']:placement.append(k8s_series(pod['pod'],{'scope':scope,**k8s_pod_labels(pod),'signal':signal},pod[signal]))
PLACEMENT=k8s_fixture('placement',placement)
# 3,000 CFS periods is five minutes of 100 ms periods.
THROTTLE=k8s_fixture('cpu_throttling',[item for pod in K8S_RUNNING for item in [
 k8s_series(pod['pod'],{**k8s_pod_labels(pod),'signal':'periods'},3000),
 k8s_series(pod['pod'],{**k8s_pod_labels(pod),'signal':'throttled'},3000*K8S_THROTTLED.get(pod['deployment'],.004),shape={'profile':'saturation','amount':.3,'incident':0,'max':3000})]])
# Readiness: 1 ready, 0 not ready. A pod waiting for a node is never ready. The pod with 14 restarts is not ready for
# part of the range; the sign of its swing keeps its latest sample ready, as the deployment's availability says.
def k8s_swing(index,amplitude): return amplitude if math.sin(index)>=0 else -amplitude
POD_READY=k8s_fixture('pod_ready',[k8s_series(pod['pod'],k8s_pod_labels(pod),0 if not pod['node'] else 1.45 if pod['restarts']>9 else 1,variation=k8s_swing(index,.6) if pod['restarts']>9 else 0) for index,pod in enumerate(K8S_PODS)])
POD_RESTARTS=k8s_fixture('pod_restarts',[k8s_series(pod['pod'],k8s_pod_labels(pod),pod['restarts']) for pod in K8S_RUNNING])
# The cluster table lists pods that have restarted, most restarts first.
TOP_RESTARTS=k8s_fixture('top_pod_restarts',[k8s_series(pod['pod'],k8s_pod_labels(pod),pod['restarts']) for pod in sorted(K8S_RUNNING,key=lambda pod:-pod['restarts']) if pod['restarts']][:6])
POD_MEMORY_SHARE=k8s_fixture('pod_memory_limit_share',[k8s_series(pod['pod'],k8s_pod_labels(pod),100*pod['memory-usage']/pod['memory-limit'],shape={'profile':'sawtooth','amount':.07,'period':4200,'max':100}) for pod in K8S_RUNNING])
def k8s_replicas(namespace,deployment):
 pods=k8s_in(K8S_PODS,namespace=namespace,deployment=deployment);return len(pods),len([pod for pod in pods if pod['node']])
AVAILABILITY=k8s_fixture('deployment_availability',[k8s_series(deployment,{'namespace':namespace,'deployment':deployment},100*k8s_replicas(namespace,deployment)[1]/k8s_replicas(namespace,deployment)[0]) for namespace,deployment in k8s_deployments])
REPLICAS=k8s_fixture('deployment_replicas',[k8s_series(state.title(),{'namespace':namespace,'deployment':deployment,'state':state},k8s_replicas(namespace,deployment)[index]) for namespace,deployment in k8s_deployments for index,state in enumerate(['desired','available'])])
DEPLOYMENT_RESOURCES=k8s_fixture('deployment_resources',[item for namespace,deployment in k8s_deployments for item in k8s_resources(deployment,{'namespace':namespace,'deployment':deployment},k8s_in(K8S_RUNNING,namespace=namespace,deployment=deployment),['cpu-usage','memory-usage'])])

K8S_ID='paprika-kubernetes-explorer'
K8S_BOARD={name:'example-'+K8S_ID.replace('explorer',name) for name in ['cluster','namespace','workload']}
def k8s_drilldown(target,*labels): return {'id':'open-'+target,'title':'Open '+target,'dashboardId':K8S_BOARD[target],'carryTimeRange':True,'bindings':[{'variable':label,'source':'label','value':label} for label in labels]}
OPEN_NAMESPACE=[k8s_drilldown('namespace','namespace')];OPEN_WORKLOAD=[k8s_drilldown('workload','namespace','deployment')]
FILTER_PODS=[{'variable':'pod','source':'label','value':'pod'}]
def k8s_values(label,selector): return {'type':'labelValues','providerId':'example-prometheus','label':label,'selector':selector,'limit':100}
NAMESPACE_VARIABLE={'name':'namespace','label':'Namespace','defaultValue':'payments','source':k8s_values('namespace',POD_READY)}
PODS_VARIABLE={'name':'pod','label':'Pods','multi':True,'allowAll':True,'defaultValue':[],'source':k8s_values('pod',POD_RESOURCES+'{namespace={{namespace}},signal="cpu-usage"}')}
DEPLOYMENT_VARIABLE={'name':'deployment','label':'Deployment','defaultValue':'fraud-worker','source':k8s_values('deployment',AVAILABILITY+'{namespace={{namespace}}}')}
NS='namespace={{namespace}}';WORKLOAD=NS+',deployment={{deployment}}'
READY=[{'value':0,'status':'critical','label':'Not ready'},{'value':1,'status':'ok','label':'Ready'}]
AVAILABLE=[{'value':0,'status':'critical','label':'No replicas'},{'value':1,'status':'warning','label':'Below desired'},{'value':100,'status':'ok','label':'Available'}]
LINES={'min':0,'showLegend':True,'showGrid':True,'seriesColorMode':'index'}
def k8s_widget(board,key,title,query,layout,type='timeseries',unit='',options=None,plugin=None,config=None,**extra):
 x,y,w,h=layout
 widget={'id':board+'-'+key,'title':title,'type':'plugin' if plugin else type,'providerId':'example-prometheus','query':query,'unit':unit,'options':{'showTooltip':True,'decimals':2,**(options or {})},'layout':{'x':x,'y':y,'w':w,'h':h},**extra}
 if plugin:widget.update(pluginId=plugin,dataKind='metrics',config=config or {})
 return widget
def k8s_stat(board,key,title,query,column,unit='',decimals=0,thresholds=None,sparkline=False):
 return k8s_widget(board,key,title,query,(column*3,0,3,2),type='stat',unit=unit,options={'decimals':decimals,'showSparkline':sparkline,**({'thresholds':thresholds} if thresholds else {})})
def k8s_history(label,series=12): return {'maxSeries':series,'maxPoints':90,'labelField':label,'showTimeAxis':True}

cluster=[
 k8s_stat('cluster','nodes-not-ready','Nodes not ready',SUMMARY+'{stat="nodes-not-ready"}',0,thresholds=[{'value':0,'status':'ok','label':'All ready'},{'value':1,'status':'critical','label':'Not ready'}]),
 k8s_stat('cluster','pods-running','Pods running',SUMMARY+'{stat="pods-running"}',1),
 k8s_stat('cluster','pods-pending','Pods waiting for a node',SUMMARY+'{stat="pods-pending"}',2,thresholds=[{'value':0,'status':'ok','label':'None'},{'value':1,'status':'warning','label':'Waiting'},{'value':5,'status':'critical','label':'Many waiting'}]),
 k8s_stat('cluster','cpu-reserved','CPU reserved by requests',SUMMARY+'{stat="cpu-reserved"}',3,unit='%',decimals=1,thresholds=[{'value':0,'status':'ok','label':'Room to schedule'},{'value':80,'status':'warning','label':'Mostly reserved'},{'value':95,'status':'critical','label':'Fully reserved'}]),
 k8s_widget('cluster','placement','Where the pods run',PLACEMENT+'{scope="cluster"}',(0,2,7,6),plugin='kubernetes-placement',config={'resource':'cpu','pressure':.85,'showPods':True},
  description="A node's box is its allocatable CPU; a pod's tile is its CPU request. Choose a pod to open its namespace.",drilldowns=OPEN_NAMESPACE),
 k8s_widget('cluster','node-resources','Use, requests and limits by node',NODE_RESOURCES,(7,2,5,3),plugin='kubernetes-resource-bars',config={'groupLabel':'node','maxGroups':3,'showLimits':True,'showValues':True}),
 k8s_widget('cluster','node-readiness','Node readiness',NODE_READY,(7,5,5,3),options={'decimals':0,'thresholds':READY},plugin='status-history',config=k8s_history('node')),
 k8s_widget('cluster','namespace-cpu','CPU use by namespace',NAMESPACE_RESOURCES+'{signal="cpu-usage"}',(0,8,7,5),unit='cores',options=LINES,description='Choose a namespace to open it.',drilldowns=OPEN_NAMESPACE),
 k8s_widget('cluster','namespace-memory','Memory use by namespace',NAMESPACE_RESOURCES+'{signal="memory-usage"}',(7,8,5,5),type='bar',unit='B',options={'decimals':1},drilldowns=OPEN_NAMESPACE),
 k8s_widget('cluster','deployment-availability','Deployment availability',AVAILABILITY,(0,13,7,4),type='heatmap',unit='%',options={'decimals':0,'showLegend':False,'thresholds':AVAILABLE},
  description='Share of desired replicas available.',drilldowns=OPEN_WORKLOAD),
 k8s_widget('cluster','pod-restarts','Pods that restarted',TOP_RESTARTS,(7,13,5,4),type='table',options={'decimals':0},description='Current counters, not restarts within this range. Choose a pod to open its workload.',drilldowns=OPEN_WORKLOAD),
]
namespace=[
 k8s_stat('namespace','pods-running','Pods running',NAMESPACE_SUMMARY+'{'+NS+',stat="pods-running"}',0),
 k8s_stat('namespace','deployments-short','Deployments below desired',NAMESPACE_SUMMARY+'{'+NS+',stat="deployments-short"}',1,thresholds=[{'value':0,'status':'ok','label':'All available'},{'value':1,'status':'warning','label':'Below desired'}]),
 k8s_stat('namespace','cpu','CPU use',NAMESPACE_RESOURCES+'{'+NS+',signal="cpu-usage"}',2,unit='cores',decimals=2,sparkline=True),
 k8s_stat('namespace','memory','Memory use',NAMESPACE_RESOURCES+'{'+NS+',signal="memory-usage"}',3,unit='B',decimals=1,sparkline=True),
 k8s_widget('namespace','resource-trend','Use against requests',NAMESPACE_RESOURCES+'{'+NS+'}',(0,2,5,5),plugin='kubernetes-resource-trend',config={'showNetwork':True,'showRequested':True,'fill':True}),
 k8s_widget('namespace','pod-resources','Use, requests and limits by pod',POD_RESOURCES+'{'+NS+'}',(5,2,7,5),plugin='kubernetes-resource-bars',config={'groupLabel':'pod','maxGroups':6,'showLimits':True,'showValues':True},
  description='Choose a pod to filter the charts to it.',selectionBindings=FILTER_PODS),
 k8s_widget('namespace','cpu-throttling','CPU throttling by pod',THROTTLE+'{'+NS+'}',(0,7,5,5),plugin='kubernetes-throttle-matrix',config={'groupLabel':'pod','rows':6,'ceiling':50},
  description='Throttled CFS periods as a share of all periods. Choose a pod to filter the charts to it.',selectionBindings=FILTER_PODS),
 k8s_widget('namespace','cpu-by-pod','CPU use by pod',POD_RESOURCES+'{'+NS+',signal="cpu-usage",pod=~{{pod}}}',(5,7,7,5),unit='cores',options={'decimals':2,'showLegend':True},plugin='stacked-timeseries',config={'display':'area','maxSeries':8,'maxPoints':120,'legendDisplay':'compact','legendPosition':'right'},
  description='Stacked, so the top edge is the namespace total.',drilldowns=OPEN_WORKLOAD),
 k8s_widget('namespace','memory-by-pod','Memory use by pod',POD_RESOURCES+'{'+NS+',signal="memory-usage",pod=~{{pod}}}',(0,12,12,4),unit='B',options={**LINES,'decimals':1},drilldowns=OPEN_WORKLOAD),
 k8s_widget('namespace','deployments','Deployments',AVAILABILITY+'{'+NS+'}',(7,16,5,4),type='table',unit='%',options={'decimals':0},description='Available replicas as a share of desired. Choose a deployment to open it.',drilldowns=OPEN_WORKLOAD),
 k8s_widget('namespace','pod-readiness','Pod readiness',POD_READY+'{'+NS+'}',(0,16,7,4),options={'decimals':0,'thresholds':READY},plugin='status-history',config=k8s_history('pod')),
]
workload=[
 k8s_stat('workload','availability','Availability',AVAILABILITY+'{'+WORKLOAD+'}',0,unit='%',thresholds=AVAILABLE),
 k8s_stat('workload','replicas','Replicas available',REPLICAS+'{'+WORKLOAD+',state="available"}',1),
 k8s_stat('workload','cpu','CPU use',DEPLOYMENT_RESOURCES+'{'+WORKLOAD+',signal="cpu-usage"}',2,unit='cores',decimals=2,sparkline=True),
 k8s_stat('workload','memory','Memory use',DEPLOYMENT_RESOURCES+'{'+WORKLOAD+',signal="memory-usage"}',3,unit='B',decimals=1,sparkline=True),
 k8s_widget('workload','pod-resources','Use, requests and limits by pod',POD_RESOURCES+'{'+WORKLOAD+'}',(0,2,7,3),plugin='kubernetes-resource-bars',config={'groupLabel':'pod','maxGroups':3,'showLimits':True,'showValues':True}),
 k8s_widget('workload','memory-limit-share','Memory use against the limit',POD_MEMORY_SHARE+'{'+WORKLOAD+'}',(7,2,5,3),unit='%',options={'decimals':0,'thresholds':[{'value':0,'status':'ok','label':'Headroom'},{'value':80,'status':'warning','label':'Near the limit'},{'value':95,'status':'critical','label':'At the limit'}]},
  plugin='threshold-gauge',config={'display':'segmented','seriesMode':'all','columns':1,'maxSeries':4,'segments':32,'showThresholds':True,'showStatus':True}),
 k8s_widget('workload','cpu-by-pod','CPU use by pod',POD_RESOURCES+'{'+WORKLOAD+',signal="cpu-usage"}',(0,5,6,4),unit='cores',options={'decimals':2},plugin='small-multiples',config={'maxSeries':3,'columns':3,'maxPoints':120}),
 k8s_widget('workload','memory-by-pod','Memory use by pod',POD_RESOURCES+'{'+WORKLOAD+',signal="memory-usage"}',(6,5,6,4),unit='B',options={'showLegend':True,'showGrid':True,'seriesColorMode':'index','decimals':1}),
 k8s_widget('workload','replica-history','Replicas',REPLICAS+'{'+WORKLOAD+'}',(0,9,4,4),options={**LINES,'decimals':0}),
 k8s_widget('workload','pod-readiness','Pod readiness',POD_READY+'{'+WORKLOAD+'}',(4,9,4,4),options={'decimals':0,'thresholds':READY},plugin='status-history',config=k8s_history('pod',6)),
 k8s_widget('workload','restarts','Container restarts',POD_RESTARTS+'{'+WORKLOAD+'}',(8,9,4,4),type='table',options={'decimals':0},description='Current counters, not restarts within this range.'),
]
# paprika-charts' fleet comparison: services of every kind against their requests and limits, labelled by service, tier,
# team and region. One bursts over its CPU request, one presses on its memory limit, one has no limits and one idles.
GIB=2**30
K8S_FLEET_SERVICES=[ # service, tier, team, region, (cpu use, request, limit), (memory use, request, limit) in GiB; None for no limit
 ('vllm-gpu-router','inference','ml-platform','us-east',(3.45,2.5,4),(7.2,6,8)),
 ('postgres-primary','data','core-data','us-east',(1.62,2.5,4),(14.2,12,16)),
 ('kafka-ingestor','streaming','core-data','eu-west',(2.35,2,None),(4.6,4,None)),
 ('checkout-gateway','edge','commerce','us-east',(1.88,2,3),(2.1,2.5,4)),
 ('search-indexer','data','discovery','eu-west',(1.45,1.5,3),(5.1,6,8)),
 ('session-cache','cache','commerce','us-east',(.58,1,2),(6.8,8,10)),
 ('edge-envoy','edge','platform','ap-south',(.95,1.5,2.5),(1.2,2,3)),
 ('billing-cron','batch','finance','eu-west',(.14,1.5,3),(420/1024,3,4)),
]
K8S_FLEET_SHAPES={ # the CPU and the memory use shapes of each service
 'vllm-gpu-router':({'profile':'saturation','amount':.14,'incident':0,'max':4},{'profile':'sawtooth','amount':.05,'period':3600,'max':8*GIB}),
 'postgres-primary':({'profile':'saturation','amount':.12,'incident':0},{'profile':'level','amount':.02}),
 'kafka-ingestor':({'profile':'saturation','amount':.14,'incident':0},{'profile':'sawtooth','amount':.07,'period':4800}),
 'checkout-gateway':({'profile':'saturation','amount':.12,'incident':0},{'profile':'sawtooth','amount':.06,'period':4200}),
 'search-indexer':({'profile':'saturation','amount':.15,'incident':0},{'profile':'sawtooth','amount':.08,'period':5400}),
 'session-cache':({'profile':'level','amount':.08},{'profile':'level','amount':.03}),
 'edge-envoy':({'profile':'saturation','amount':.12,'incident':0},{'profile':'level','amount':.05}),
 'billing-cron':({'profile':'level','amount':.12},{'profile':'level','amount':.04}),
}
def k8s_fleet_series(service,tier,team,region,cpu,memory):
 labels=lambda signal:{'service':service,'tier':tier,'team':team,'region':region,'signal':signal}
 out=[]
 for resource,(use,request,limit),shape,scale in [('cpu',cpu,K8S_FLEET_SHAPES[service][0],1),('memory',memory,K8S_FLEET_SHAPES[service][1],GIB)]:
  amount=lambda value:int(value*scale) if scale>1 else value
  out.append({'name':service,'labels':labels(resource+'-usage'),'base':amount(use),'shape':shape})
  out.append({'name':service,'labels':labels(resource+'-request'),'base':amount(request)})
  if limit is not None:out.append({'name':service,'labels':labels(resource+'-limit'),'base':amount(limit)})
 return out
# Added to FIXTURES after the studies' fixtures, where paprika-charts put it.
K8S_FLEET={'id':'paprika-kubernetes-explorer-workload-fleet','metric':'paprika_example_kubernetes_workload_fleet','series':[item for row in K8S_FLEET_SERVICES for item in k8s_fleet_series(*row)]}
K8S_FLEET_WIDGET={'id':'cluster-fleet-comparison','title':'Service fleet CPU & memory vs requests',
 'description':'Heterogeneous workloads: burst over request, memory pressure, missing limits, and idle headroom. Group by service, tier, team, or region.',
 'type':'plugin','providerId':'example-prometheus','query':K8S_FLEET['metric'],'unit':'','options':{'showTooltip':True,'decimals':2,'resourceLabelTheme':'badge-pills'},
 'layout':{'x':0,'y':17,'w':12,'h':7},'pluginId':'kubernetes-resource-bars','dataKind':'metrics',
 'config':{'groupLabel':'service','labelTheme':'badge-pills','maxGroups':8,'showLimits':True,'showValues':True}}
K8S_NOTE='Illustrative data for a synthetic three-node Kubernetes cluster. '
k8s_dashboards=[
 ('cluster','Cluster',K8S_NOTE+'Nodes, placement and namespaces. Choose a namespace or a deployment to open it.',None,cluster),
 ('namespace','Namespace',K8S_NOTE+'One namespace: use against requests, throttling and pods. Choose a pod to filter the charts, or a deployment to open it.',[NAMESPACE_VARIABLE,PODS_VARIABLE],namespace),
 ('workload','Workload',K8S_NOTE+'One deployment: replicas, pods, memory against the limit and restarts.',[NAMESPACE_VARIABLE,DEPLOYMENT_VARIABLE],workload),
]
e={'id':K8S_ID,'title':'Kubernetes explorer','project':'paprika','description':'Three linked dashboards for a synthetic cluster: the cluster, one namespace and one workload. They show drilldowns, click-to-filter, variables read from the data and the Kubernetes widgets.',
 'source':{'revision':'working-tree','paths':['ui/packages/insights/src/repository-examples/generate.py']},
 'sample':{'dashboards':[{'schemaVersion':1,'id':K8S_BOARD[name],'title':title+' · Sample','description':description,'folder':'Repository examples/Kubernetes explorer','timeRange':'6h','refreshInterval':0,**({'variables':copy.deepcopy(defs)} if defs else {}),'widgets':widgets} for name,title,description,defs,widgets in k8s_dashboards]},
 'liveStatus':'unavailable','providers':[],'coverage':[],
 'limitations':['Supplementary synthetic coverage: drilldowns between dashboards, click-to-filter, label-value variables, a multi-value variable and the Kubernetes widgets. The queries are sample fixture selectors written on the widgets; there are no saved queries and no live provider equivalent. docs/design/insights/kubernetes-widgets.md has the PromQL for a real cluster.']}
for name,title,_,_,widgets in k8s_dashboards:
 for widget in widgets:
  c=coverage(e,widget['id'],widget['title'],'paprika-feature',notes=[title+': supplemental synthetic capability example, not a cloned source dashboard.']);c['sampleWidgetIds'].append(widget['id']);c['status']='unsupported-live'
# paprika-charts added the fleet comparison with no coverage entry of its own.
cluster.append(K8S_FLEET_WIDGET)
CATALOG.append(e)

# The Storefront: realistic sample series, shared incidents and the chart types no source dashboard uses.
sys.path.insert(0,str(OUT))
import storefront
e,storefront_fixtures=storefront.build()
CATALOG.append(e);FIXTURES.extend(storefront_fixtures)
import studies
e,studies_fixtures=studies.build()
CATALOG.append(e);FIXTURES.extend(studies_fixtures)
FIXTURES.append(K8S_FLEET)
# paprika-charts' presentation pass over the entries above: palettes, stat tones and icons, gauge and cell styles.
import restyle
for e in CATALOG: restyle.apply(e)
# Paprika's high-density showcases, which paprika-charts added in their final style.
import showcase
e,showcase_fixtures=showcase.build()
CATALOG.append(e);FIXTURES.extend(showcase_fixtures)
# Engineering & Product Packs: PostgreSQL Analytics, Frontend Health (Web Vitals & RUM), Product & API Delivery.
import engineering_packs
e,engineering_fixtures=engineering_packs.build()
CATALOG.append(e);FIXTURES.extend(engineering_fixtures)
# Paprika Control Plane & GitOps Delivery showcase.
import control_plane
e,cp_fixtures=control_plane.build()
CATALOG.append(e);FIXTURES.extend(cp_fixtures)

# Strong generator invariants; runtime schemas and query execution are also covered in TypeScript tests.
assert len(CATALOG)==22
assert len({e['id'] for e in CATALOG})==len(CATALOG)
assert len({f['metric'] for f in FIXTURES})==len(FIXTURES)
assert sum(1 for e in CATALOG[:7] for c in e['coverage'] if c.get('language'))==96
for e in CATALOG:
 for mode in ['sample','live']:
  if mode not in e:continue
  b=e[mode];widgets=[w for d in b['dashboards'] for w in d['widgets']]
  assert all(len(d['widgets'])<=48 for d in b['dashboards'])
  assert len({w['id'] for w in widgets})==len(widgets)
  # A widget reads a saved query or carries its own; the Kubernetes explorer's, the Storefront's, the studies', the
  # showcases' and the engineering packs' are written on the widgets. Every saved query is used, by a widget or as a source of event markers.
  used=[w['queryRef']['id'] for w in widgets if 'queryRef' in w]
  marks={source['queryRef']['id'] for source in [d.get('annotationSource') for d in b['dashboards']]+[w.get('annotationSource') for w in widgets] if source}
  assert len(used)==len(set(used)) and {q['id'] for q in b.get('savedQueries',[])}==set(used)|marks
  assert all(len(q['query'])<=8192 for q in b.get('savedQueries',[]))
# Numbers are written as JavaScript writes them: a whole float such as 240.0 as 240.
def js_numbers(value):
 if isinstance(value,float) and value.is_integer() and abs(value)<2**53: return int(value)
 if isinstance(value,dict): return {k:js_numbers(v) for k,v in value.items()}
 if isinstance(value,list): return [js_numbers(v) for v in value]
 return value
for path,data in [(OUT/'catalog.json',CATALOG),(OUT/'catalog-meta.json',{'count':len(CATALOG),'ids':[e['id'] for e in CATALOG]}),(OUT/'fixtures.json',FIXTURES),(DOC/'source-coverage.json',{'version':1,'canonicalDashboardCount':14,'supplementalCollections':8,'sourceGrafanaTargets':96,'entries':[{k:e[k] for k in ['id','title','project','source','liveStatus','coverage','limitations']} for e in CATALOG]})]:
 path.write_text(json.dumps(js_numbers(data),ensure_ascii=False,indent=2)+'\n')

# Also keep chart-sources.generated.json populated with TypeScript and Terraform snippets for engineering packs.
def _ts_val(v,indent=2):
 pad=' '*indent
 if isinstance(v,bool): return 'true' if v else 'false'
 if v is None: return 'null'
 if isinstance(v,(int,float)): return str(int(v) if isinstance(v,float) and v.is_integer() else v)
 if isinstance(v,str): return json.dumps(v,ensure_ascii=False)
 if isinstance(v,list):
  if not v: return '[]'
  if all(isinstance(x,(str,int,float,bool)) for x in v) and sum(len(str(x)) for x in v)<64:
   return '['+', '.join(_ts_val(x,indent) for x in v)+']'
  return '[\n'+',\n'.join(pad+'  '+_ts_val(x,indent+2) for x in v)+',\n'+pad+']'
 if isinstance(v,dict):
  if not v: return '{}'
  items=[f'{k if k.isidentifier() else json.dumps(k)}: {_ts_val(val,indent+2)}' for k,val in v.items()]
  if all(isinstance(val,(str,int,float,bool)) for val in v.values()) and sum(len(s) for s in items)<72:
   return '{ '+', '.join(items)+' }'
  return '{\n'+',\n'.join(pad+'  '+it for it in items)+',\n'+pad+'}'
 return json.dumps(v)

def _tf_val(v,indent=2):
 pad=' '*indent
 if isinstance(v,bool): return 'true' if v else 'false'
 if v is None: return 'null'
 if isinstance(v,(int,float)): return str(int(v) if isinstance(v,float) and v.is_integer() else v)
 if isinstance(v,str): return json.dumps(v,ensure_ascii=False)
 if isinstance(v,list):
  if not v: return '[]'
  if all(isinstance(x,(str,int,float,bool)) for x in v) and sum(len(str(x)) for x in v)<64:
   return '['+', '.join(_tf_val(x,indent) for x in v)+']'
  return '[\n'+',\n'.join(pad+'  '+_tf_val(x,indent+2) for x in v)+',\n'+pad+']'
 if isinstance(v,dict):
  if not v: return '{}'
  items=[(k if k.isidentifier() else json.dumps(k), _tf_val(val,indent+2)) for k,val in v.items()]
  if all(isinstance(val,(str,int,float,bool)) for val in v.values()) and sum(len(k)+len(val) for k,val in items)<68:
   return '{ '+', '.join(f'{k} = {val}' for k,val in items)+' }'
  w=max(len(k) for k,_ in items)
  return '{\n'+'\n'.join(f'{pad}  {k.ljust(w)} = {val}' for k,val in items)+'\n'+pad+'}'
 return json.dumps(v)

def _render_widget_sources(widget):
 wtype=widget['type']
 wid=widget['id']
 title=widget['title']
 fn='plugin' if wtype=='plugin' else wtype
 ts_body=[]
 if widget.get('description'): ts_body.append(f'  description: {json.dumps(widget["description"],ensure_ascii=False)},')
 if widget.get('dataKind'): ts_body.append(f'  dataKind: {json.dumps(widget["dataKind"])},')
 ts_body.append(f'  providerId: {json.dumps(widget["providerId"])},')
 ts_body.append(f'  query: {json.dumps(widget["query"],ensure_ascii=False)},')
 ts_body.append(f'  unit: {json.dumps(widget.get("unit",""))},')
 if 'config' in widget: ts_body.append(f'  config: {_ts_val(widget["config"],2)},')
 if 'options' in widget: ts_body.append(f'  options: {_ts_val(widget["options"],2)},')
 ts_body.append(f'  layout: {_ts_val(widget["layout"],2)},')
 call_head=f'plugin({json.dumps(widget["pluginId"])}, {json.dumps(wid)}, {json.dumps(title,ensure_ascii=False)}, {{' if wtype=='plugin' else f'{fn}({json.dumps(wid)}, {json.dumps(title,ensure_ascii=False)}, {{'
 ts=f'import {{ {fn} }} from "@paprika/insights"\n\nexport const widget = {call_head}\n'+'\n'.join(ts_body)+'\n})\n'
 tf_lines=[
  f'  id = {json.dumps(wid)}',
  f'  title = {json.dumps(title,ensure_ascii=False)}',
 ]
 if widget.get('description'): tf_lines.append(f'  description = {json.dumps(widget["description"],ensure_ascii=False)}')
 tf_lines.append(f'  type = {json.dumps(wtype)}')
 if wtype=='plugin': tf_lines.append(f'  plugin_id = {json.dumps(widget["pluginId"])}')
 tf_lines.append(f'  provider = {json.dumps(widget["providerId"])}')
 tf_lines.append(f'  query = {json.dumps(widget["query"],ensure_ascii=False)}')
 if widget.get('dataKind'): tf_lines.append(f'  data_kind = {json.dumps(widget["dataKind"])}')
 tf_lines.append(f'  unit = {json.dumps(widget.get("unit",""))}')
 if 'options' in widget: tf_lines.append(f'  options = jsonencode({_tf_val(widget["options"],2)})')
 if 'config' in widget: tf_lines.append(f'  config = jsonencode({_tf_val(widget["config"],2)})')
 tf_lines.append(f'  layout = {_tf_val(widget["layout"],2)}')
 tf='widget {\n'+'\n'.join(tf_lines)+'\n}\n'
 return {'typescript':ts,'terraform':tf}

sources_path=OUT.parent/'chart-browser'/'chart-sources.generated.json'
if sources_path.exists():
 sources=json.loads(sources_path.read_text())
 for entry in CATALOG:
  if entry['id']!=engineering_packs.ID: continue
  for dashboard in entry['sample']['dashboards']:
   for widget in dashboard['widgets']:
    sources[f'{dashboard["id"]}/{widget["id"]}']=_render_widget_sources(js_numbers(widget))
 source_text=json.dumps(dict(sorted(sources.items())),ensure_ascii=False,indent=2)+'\n'
 sources_path.write_text(source_text)
 packed=base64.b64encode(gzip.compress(source_text.encode(),mtime=0)).decode('ascii')
 sources_path.with_suffix('.ts').write_text('// Generated by the chart source generator. DO NOT EDIT.\nexport default "'+packed+'"\n')

print(f'Generated {len(CATALOG)} entries, {len(FIXTURES)} fixtures and all 96 Grafana targets.')
