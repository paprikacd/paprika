"use client"

import { NO_DATA } from "../benign-states";
import { useEffect, useId, useMemo, useRef, useState } from "react"
import { z } from "zod"
import { formatMetric, EmptyState, ObservationTooltip } from "../chart-renderers"
import { axisScale, isIdentifierColumn, niceDomain, recordNumberText, ticksWithin } from "../units"
import type { RecordFrame } from "../schema"
import { DashboardWindowProvider } from "../dashboard-window"
import { useDashboardTimeZone } from "../dashboard-time-zone"
import { formatTimeTick } from "../chart-data"
import { displaySeriesNames, fallbackIdentityTitle } from "../series-display"
import { truncationNote } from "../truncation"
import { TimeWindowLens } from "../time-window-lens"
import { WidgetFooterActions } from "../widget-footer"
import { assignSeriesColors } from "../series-colors"
import { seriesSlot } from "../series-palette"
import type { ObservationWindow } from "../time-window"
import { getWidgetDefinition, registerWidgetPlugin, type WidgetRendererProps } from "../widget-registry"
import { seriesShown } from "../benign-states"
import { useObservationOwner } from "../observation-owner"
import { isRestoringTooltipFocus } from "../tooltip-focus"
import { readTooltipPlacement } from "../tooltip-position"
import { TooltipSubWidget } from "../tooltip-widgets"
import { useAppliedFilter } from "../selection-state"
import { MARKS, seriesLineWidth } from "../chart-kit/defaults"
import styles from "./records.module.css"
import tooltipStyles from "../chart-styles.module.css"

const key = z.string().min(1).max(128)
const configSchema = z.strictObject({
  x:key, y:z.array(key).min(1).max(8), group:key.optional(), rightAxis:z.array(key).max(8).optional(),
  annotations:z.array(z.strictObject({x:z.union([z.string().max(256),z.number().finite()]),label:z.string().min(1).max(100)})).max(20).optional(),
}).superRefine((value,context)=>{
  if (new Set(value.y).size !== value.y.length || value.rightAxis?.some(name=>!value.y.includes(name))) context.addIssue({code:"custom",message:"Choose unique value columns; right-axis columns must also be in y"})
})
type Config = z.infer<typeof configSchema>
type Datum = { x:number; value:number|null; row:RecordFrame["rows"][number] }
type PlotSeries = {name:string;key:string;group?:string;right:boolean;unit:string;points:Datum[]}

function plotData(frame:RecordFrame, config:Config) {
  const locate = (name:string) => {const index=frame.columns.findIndex(c=>c.key===name);if(index<0)throw new Error(`Missing chart column “${name}”.`);return index}
  const x=locate(config.x), group=config.group ? locate(config.group) : -1, category=frame.columns[x].type !== "number" && frame.columns[x].type !== "timestamp"
  const categories=[...new Set(frame.rows.flatMap(row=>row[x]===null?[]:[String(row[x])]))]
  const position=(value:string|number|boolean|null)=>value===null ? NaN : category ? categories.indexOf(String(value)) : frame.columns[x].type==="timestamp" ? Date.parse(String(value)) : Number(value)
  const groups=new Map<string,PlotSeries>()
  let omitted=0
  for(const name of config.y) {
    const y=locate(name)
    if(frame.columns[y].type!=="number")throw new Error(`Choose a numeric column for “${name}”.`)
    for(const row of frame.rows) {
      const at=position(row[x]);if(!Number.isFinite(at)){omitted++;continue}
      const groupName=group>=0?String(row[group]??"Unknown"):"", id=JSON.stringify([name,group>=0?row[group]:null])
      let series=groups.get(id)
      if(!series){series={name:[groupName,frame.columns[y].label??name].filter(Boolean).join(" · "),key:name,group:group>=0?groupName:undefined,right:config.rightAxis?.includes(name)??false,unit:frame.columns[y].unit??"",points:[]};groups.set(id,series)}
      if(series.points.some(point=>point.x===at))throw new Error("Duplicate chart coordinates. Aggregate the source query or choose a grouping column.")
      series.points.push({x:at,value:typeof row[y]==="number"?row[y] as number:null,row})
    }
  }
  const series=[...groups.values()].map(entry=>({...entry,points:entry.points.toSorted((a,b)=>a.x-b.x)}))
  return {series,position,category,categories,omitted,xColumn:frame.columns[x],groupKey:config.group}
}

function RecordChart({widget,result,onContextChange,embedded,bar=false}:WidgetRendererProps & {bar?:boolean}) {
  const timeZone = useDashboardTimeZone()
  const unique=useId()
  const plot=useRef<SVGSVGElement>(null)
  const [bounds,setBounds]=useState({width:600,height:280})
  const frame=result.records
  const data=useMemo(()=>frame?.rows.length?plotData(frame,configSchema.parse(widget.config??{})):undefined,[frame,widget.config])
  const [selected,setSelected]=useState<{source:NonNullable<typeof data>; window:ObservationWindow}>()
  const zoom=selected && selected.source===data?selected.window:undefined
  const tooltipEnabled=widget.options?.showTooltip!==false
  const revision=useMemo(()=>({data,zoom,tooltipEnabled}),[data,zoom,tooltipEnabled])
  // Points are kept by their series and position in it; a new data set or zoom closes the panel.
  const owner=useObservationOwner({enabled:tooltipEnabled,retention:{revision}})
  const isApplied = useAppliedFilter()
  const accessiblePoints=useMemo(()=>data?.series.slice(0,24).flatMap((entry,seriesIndex)=>entry.points.filter(point=>!zoom||point.x>=zoom.start&&point.x<=zoom.end).slice(0,bar?100:1000).filter(point=>point.value!==null).map(point=>({seriesIndex,point})))??[],[data,zoom,bar])
  const lensSeries=useMemo(()=>data?.xColumn.type==="timestamp"?data.series.slice(0,24).map(entry=>({name:entry.name,labels:{},points:entry.points.map(point=>({timestamp:point.x,value:point.value}))})):[],[data])
  // Each column keeps its colour across zoom and refresh. Records carry no labels, so the series name is its identity.
  // Identity is the group's label, so a record group "checkout" shares a colour with the Prometheus series {service="checkout"}.
  // Without a group, the column is the identity.
  const seriesColors=useMemo(()=>assignSeriesColors(data?.series.map(entry=>({name:entry.key,labels:entry.group!==undefined&&data.groupKey?{[data.groupKey]:entry.group}:undefined}))??[],{mode:widget.options?.seriesColorMode,palette:widget.options?.palette,widgetColor:widget.color}),[data,widget.color,widget.options?.palette,widget.options?.seriesColorMode])
  const colorOf=(index:number)=>seriesColors[index]?.color??seriesSlot(index,widget.options?.palette)
  useEffect(()=>{
    const element=plot.current
    if(!element)return
    const measure=()=>{
      const {width,height}=element.getBoundingClientRect()
      if(width<=0||height<=0)return
      setBounds(previous=>Math.abs(previous.width-width)<.5&&Math.abs(previous.height-height)<.5?previous:{width,height})
    }
    measure()
    const observer=new ResizeObserver(measure)
    observer.observe(element)
    return ()=>observer.disconnect()
  },[frame])
  if(!frame?.rows.length||!data)return <EmptyState/>
  const config=configSchema.parse(widget.config??{})
  const series=data.series.slice(0,24).map(entry=>zoom?{...entry,points:entry.points.filter(point=>point.x>=zoom.start&&point.x<=zoom.end)}:entry)
  // Records carry no labels, so only the names matter. Shared group or column segments are dropped from the legend;
  // the full name stays in the title and srOnly text. A lone generic series named by the widget gets no legend: a
  // swatch alone would say nothing and record legends carry no reading. Its full identity stays on the plot's title.
  const recordSeries=series.map(entry=>({name:entry.name,labels:{},points:[]}))
  const identityTitle=fallbackIdentityTitle(widget,recordSeries)
  const legendNames=displaySeriesNames(recordSeries)
  const all=series.flatMap(entry=>entry.points), xs=all.map(point=>point.x)
  if(!xs.length)return <EmptyState/>
  const positions=[...new Set(xs)].sort((a,b)=>a-b), minX=positions[0], maxX=positions.at(-1)!
  const positionFraction=(value:number,min:number,max:number)=>{
    if(min===max)return 0
    const span=max-min
    // Opposite-signed finite extremes can have an infinite difference. Halve
    // first so their relative position remains finite without changing data.
    return Number.isFinite(span)?(value-min)/span:(value/2-min/2)/(max/2-min/2)
  }
  const normalizedPositions=positions.map(value=>positionFraction(value,minX,maxX))
  const spacing=positions.length>1?Math.min(...normalizedPositions.slice(1).map((value,index)=>value-normalizedPositions[index])):1
  const plotLeft=52,plotRight=Math.max(plotLeft+20,bounds.width-52),plotWidth=plotRight-plotLeft
  const plotTop=22,plotBottom=Math.max(plotTop+20,bounds.height-26),plotHeight=plotBottom-plotTop
  const yTicks=plotHeight<90?[0,.5,1]:[0,.25,.5,.75,1]
  const isStacked = bar && widget.options?.stacked === true
  const rawBarGap = widget.options?.barGap ?? MARKS.barGap
  const barGap = rawBarGap <= 1 ? Math.max(0, Math.min(12, Math.round(rawBarGap * 14))) : Math.max(0, Math.min(12, rawBarGap))
  const barRadius = Math.max(0, Math.min(12, widget.options?.barRadius ?? MARKS.barRadius))
  const gridDash = widget.options?.gridStyle === "solid" ? undefined : widget.options?.gridStyle === "dotted" ? "2 3" : "4 3"
  const staticLines = [
    ...(widget.options?.referenceLines ?? []).map((refLine, i) => ({
      key: `ref-${i}`,
      value: refLine.value,
      label: refLine.label ?? formatMetric(refLine.value, widget.unit, false, widget.options?.decimals),
      color: refLine.color ?? "var(--gamma-status-warning, #986111)",
      dashed: true,
    })),
    ...(widget.options?.thresholds ?? [])
      .filter(t => Number.isFinite(t.value) && t.value !== 0)
      .map((t, i) => ({
        key: `thr-${i}`,
        value: t.value,
        label: t.label ?? `${formatMetric(t.value, widget.unit, false, widget.options?.decimals)}`,
        color: t.color ?? (t.status === "critical" ? "var(--gamma-status-critical, #7f0a12)" : t.status === "warning" ? "var(--gamma-status-warning, #986111)" : "var(--gamma-status-ok, #4b9864)"),
        dashed: true,
      })),
  ]
  // Precompute stacked bases per x position when stacked bar mode is active.
  const stackOffsets = new Map<string, { y0: number; y1: number }>()
  if (isStacked) {
    const posTotals = new Map<number, number>()
    const negTotals = new Map<number, number>()
    series.forEach((entry, sIdx) => {
      if (entry.right) return
      for (const pt of entry.points) {
        if (pt.value === null) continue
        if (pt.value >= 0) {
          const y0 = posTotals.get(pt.x) ?? 0
          const y1 = y0 + pt.value
          posTotals.set(pt.x, y1)
          stackOffsets.set(`${sIdx}:${pt.x}`, { y0, y1 })
        } else {
          const y0 = negTotals.get(pt.x) ?? 0
          const y1 = y0 + pt.value
          negTotals.set(pt.x, y1)
          stackOffsets.set(`${sIdx}:${pt.x}`, { y0, y1 })
        }
      }
    })
  }
  // Each bar group has its own band, including the first and last category.
  // Padding the domain keeps complete bars inside the plot's clip rectangle.
  const padding=bar?spacing/2:0, domainSpan=(positions.length>1?1:0)+2*padding
  const xScale=(x:number)=>domainSpan===0?(plotLeft+plotRight)/2:plotLeft+(positionFraction(x,minX,maxX)+padding)/domainSpan*plotWidth
  const slotWidth = plotWidth * spacing / (domainSpan || 1)
  const groupFactor = Math.max(0.45, 0.84 - barGap * 0.025)
  const barWidth = isStacked
    ? Math.max(4, Math.min(40, slotWidth * groupFactor))
    : Math.max(2, Math.min(28, (slotWidth * groupFactor - Math.max(0, series.length - 1) * Math.min(barGap, 4)) / Math.max(1, series.length)))
  const barStep = isStacked ? 0 : barWidth + Math.min(barGap, 4)
  // Each side rounds to nice bounds, so its gridlines and labels fall on readable values rather than the data extent.
  const extent=(right:boolean)=>{
    const values=series.filter(s=>s.right===right).flatMap((s)=>s.points.flatMap(p=>{
      if(p.value===null)return []
      if(isStacked && !right) {
        const stacked = stackOffsets.get(`${series.indexOf(s)}:${p.x}`)
        return stacked ? [stacked.y0, stacked.y1] : [p.value]
      }
      return [p.value]
    }))
    const extra = !right ? staticLines.map(l => l.value) : []
    const [min,max]=niceDomain([Math.min(0,...values,...extra),Math.max(1,...values,...extra)],yTicks.length);
    return {min,max}
  }
  const left=extent(false),right=extent(true), scale=(value:number,isRight:boolean)=>{const range=isRight?right:left;return plotBottom-positionFraction(value,range.min,range.max)*plotHeight}
  // Each side shares one label scale across its ticks, so precision and any unit stay consistent down the axis.
  const leftTicks=ticksWithin([left.min,left.max],yTicks.length).map(tick=>({tick,fraction:positionFraction(tick,left.min,left.max)})),
  rightTicks=ticksWithin([right.min,right.max],yTicks.length).map(tick=>({tick,fraction:positionFraction(tick,right.min,right.max)})),
  leftLabels=axisScale([left.min,left.max],"",{compact:true,decimals:widget.options?.decimals,ticks:leftTicks.map(({tick})=>tick)}),
  rightLabels=axisScale([right.min,right.max],"",{compact:true,decimals:widget.options?.decimals,ticks:rightTicks.map(({tick})=>tick)});
  // Context values follow the widget's decimal places; text stays text.
  const contextText=(value:unknown)=>typeof value==="number"?formatMetric(value,"",false,widget.options?.decimals):String(value)
  const xText=(x:number,exact=false)=>data.category?data.categories[Math.round(x)]??"":data.xColumn.type==="timestamp"?(exact?new Date(x).toISOString():formatTimeTick(x,maxX-minX,timeZone)):exact?recordNumberText(x,"",data.xColumn.key):Number.isInteger(x)?recordNumberText(x,"",data.xColumn.key):formatMetric(x,"",false,widget.options?.decimals)
  // Numeric x ticks take their step's precision (decision 3). An identifier column is never grouped (10021, not 10,021),
  // and its ticks are whole ids: a mid tick between two ids is rounded to one of them.
  const numericX=!data.category&&data.xColumn.type!=="timestamp"
  const identifierX=numericX&&isIdentifierColumn(data.xColumn.key)&&!data.xColumn.unit
  const midX=minX*.5+maxX*.5
  // An identifier's middle tick is the id present nearest the midpoint, so the axis never labels an id with no record.
  const nearestId=positions.reduce((best,x)=>Math.abs(x-midX)<Math.abs(best-midX)?x:best,minX)
  const ticks=(data.category?[minX,positions[Math.floor((positions.length-1)/2)],maxX]:[minX,identifierX?nearestId:midX,maxX]).filter((x,i,list)=>list.indexOf(x)===i)
  const xAxis=numericX?axisScale([minX,maxX],"",{decimals:widget.options?.decimals,ticks}):undefined
  const xTickText=(x:number)=>xAxis?(identifierX?(Number.isInteger(x)?String(x):xAxis.label(x).replace(/,(?=\d{3})/g,"")):xAxis.label(x)):xText(x)
  const contextOf=(entry:PlotSeries,point:Datum)=>({series:entry.name,value:point.value,labels:Object.fromEntries(frame.columns.flatMap((column,i)=>point.row[i]===null?[]:[[column.key,String(point.row[i])]])),...(data.xColumn.type==="timestamp"?{timestamp:point.x}:{})})
  const select=(entry:PlotSeries,point:Datum)=>onContextChange?.(contextOf(entry,point))
  const hasFilteredMark=series.some(entry=>entry.points.some(point=>point.value!==null&&isApplied(contextOf(entry,point))))
  const keyOf=(seriesIndex:number,point:Datum)=>`${seriesIndex}:${series[seriesIndex].points.indexOf(point)}`
  const openPosition=owner.active?.key.split(":").map(Number)
  const openPoint=openPosition?series[openPosition[0]]?.points[openPosition[1]]:undefined
  const current=owner.active&&openPosition&&openPoint?{seriesIndex:openPosition[0],point:openPoint,pinned:owner.active.pinned,anchor:owner.active.anchor}:undefined
  // A hover or focus previews; a click pins. The owner keeps a pin from being replaced by a preview.
  const pinPoint=(seriesIndex:number,point:Datum)=>{if(plot.current&&tooltipEnabled)owner.pin(keyOf(seriesIndex,point),plot.current)}
  // Selecting the pinned point again releases it, as on every other observation owner; any other point is pinned and selected.
  const togglePoint=(seriesIndex:number,point:Datum)=>{if(current?.pinned&&current.point===point&&current.seriesIndex===seriesIndex){owner.dismiss();return}pinPoint(seriesIndex,point);select(series[seriesIndex],point)}
  const focusPoint=(seriesIndex:number,point:Datum)=>{
    if(!plot.current||!tooltipEnabled)return
    // Focus returned after a dismissal holds the plot without reopening the preview it just closed.
    if(isRestoringTooltipFocus())owner.holdFocus(plot.current)
    else owner.engage(keyOf(seriesIndex,point),plot.current,"focus")
  }
  const barXOf = (x: number, seriesIndex: number) =>
    isStacked
      ? xScale(x) - barWidth / 2
      : xScale(x) - ((series.length * barWidth + Math.max(0, series.length - 1) * Math.min(barGap, 4)) / 2) + seriesIndex * barStep
  const nearest=(clientX:number,clientY:number)=>{
    const box=plot.current?.getBoundingClientRect();if(!box?.width||!box.height)return undefined
    const x=(clientX-box.left)*bounds.width/box.width,y=(clientY-box.top)*bounds.height/box.height
    if(x<plotLeft||x>plotRight||y<plotTop||y>plotBottom)return undefined
    let best:{seriesIndex:number;point:Datum;distance:number}|undefined
    for(const [seriesIndex,entry] of series.entries()){
      const points=bar?entry.points.slice(0,100):entry.points
      let low=0,high=points.length
      while(low<high){const mid=(low+high)>>1;if(xScale(points[mid].x)<x)low=mid+1;else high=mid}
      for(const point of points.slice(Math.max(0,low-1),Math.min(points.length,low+1))){
        if(point.value===null)continue
        const px=xScale(point.x)
        const stacked = isStacked && !entry.right ? stackOffsets.get(`${seriesIndex}:${point.x}`) : undefined
        const py=scale(stacked ? stacked.y1 : point.value, entry.right)
        const baseY=scale(stacked ? stacked.y0 : 0, entry.right)
        const leftEdge=barXOf(point.x, seriesIndex),rightEdge=leftEdge+barWidth
        const dx=bar?Math.max(leftEdge-x,0,x-rightEdge):x-px,dy=bar?Math.max(Math.min(py,baseY)-y,0,y-Math.max(py,baseY)):y-py
        const distance=Math.hypot(dx,dy)
        if(!best||distance<best.distance)best={seriesIndex,point,distance}
      }
      // Use the drawn segment only for hit testing. The inspector still
      // reports the nearest actual sample, never an interpolated value.
      const before=points[low-1],after=points[low]
      if(!bar&&before&&after&&before.value!==null&&after.value!==null){
        const a=xScale(before.x),b=xScale(after.x)
        if(b>a&&x>=a&&x<=b){const fraction=(x-a)/(b-a),lineY=scale(before.value,entry.right)*(1-fraction)+scale(after.value,entry.right)*fraction,distance=Math.abs(y-lineY);if(!best||distance<best.distance)best={seriesIndex,point:fraction<.5?before:after,distance}}
      }
    }
    return best&&best.distance<=24?best:undefined
  }
  const tooltipId=`${unique}-observation`
  const contextFields=current?frame.columns.flatMap((column,index)=>column.key===config.x||column.key===series[current.seriesIndex].key?[]:[{column,value:current.point.row[index]}]):[]
  const anchorRect=()=>{
    if(!current)return new DOMRect();const box=current.anchor.getBoundingClientRect()
    const entry=series[current.seriesIndex],point=current.point
    const stacked = isStacked && !entry.right ? stackOffsets.get(`${current.seriesIndex}:${point.x}`) : undefined
    const x=bar ? barXOf(point.x, current.seriesIndex) + barWidth / 2 : xScale(point.x)
    const y=scale(stacked ? stacked.y1 : point.value!, entry.right)
    return new DOMRect(box.left+x*box.width/bounds.width-3,box.top+y*box.height/bounds.height-3,6,6)
  }
  return <div className={styles.wrapper} data-record-chart-host="" data-bar-stacked={isStacked || undefined}><svg ref={plot} className={styles.recordChart} viewBox={`0 0 ${bounds.width} ${bounds.height}`} role="group" aria-label={widget.title} aria-describedby={current?tooltipId:undefined} tabIndex={tooltipEnabled?0:undefined} data-record-has-filter={hasFilteredMark ? "true" : undefined}
    onPointerMove={event=>{if(event.pointerType==="touch"||!plot.current||current?.pinned)return;const hit=nearest(event.clientX,event.clientY);if(hit&&tooltipEnabled)owner.engage(keyOf(hit.seriesIndex,hit.point),plot.current,"pointer");else if(owner.active)owner.engage(owner.active.key,plot.current,"pointer");else owner.leave(plot.current,"pointer")}}
    onPointerLeave={()=>{if(plot.current)owner.leave(plot.current,"pointer")}}
    onBlur={()=>{if(plot.current)owner.leave(plot.current,"focus")}}
    onClick={event=>{if(event.target instanceof Element&&event.target.hasAttribute("data-record-mark"))return;const hit=nearest(event.clientX,event.clientY);if(!hit)return;togglePoint(hit.seriesIndex,hit.point)}}
    onFocus={event=>{if(event.target!==event.currentTarget||current||!accessiblePoints.length)return;focusPoint(accessiblePoints[0].seriesIndex,accessiblePoints[0].point)}}
    onKeyDown={event=>{if(!tooltipEnabled||event.target!==event.currentTarget)return;if(event.key==="Escape"){owner.dismiss();return}if(event.key==="Enter"&&current){event.preventDefault();if(current.pinned)owner.dismiss();else pinPoint(current.seriesIndex,current.point);return}if(!["ArrowLeft","ArrowRight"].includes(event.key)||!accessiblePoints.length)return;event.preventDefault();const index=current?accessiblePoints.findIndex(item=>item.seriesIndex===current.seriesIndex&&item.point===current.point):-1;const next=Math.max(0,Math.min(accessiblePoints.length-1,index+(event.key==="ArrowRight"?1:-1)));const target=accessiblePoints[next];if(current?.pinned)pinPoint(target.seriesIndex,target.point);else focusPoint(target.seriesIndex,target.point)}}>
    {identityTitle&&<title>{`${identityTitle} · ${series[0].name}`}</title>}<defs><clipPath id={unique}><rect data-record-plot-height={plotHeight} x={plotLeft-2} y={plotTop-6} width={plotWidth+4} height={plotHeight+8}/></clipPath></defs>
    {leftTicks.map(({tick,fraction})=><g key={`l${tick}`}>{widget.options?.showGrid!==false&&<line x1={plotLeft} x2={plotRight} y1={plotBottom-fraction*plotHeight} y2={plotBottom-fraction*plotHeight} stroke="var(--gamma-chart-grid, var(--gamma-border))" strokeDasharray={gridDash}/>}<text x={plotLeft-6} y={plotBottom+4-fraction*plotHeight} textAnchor="end">{leftLabels.label(tick)}</text></g>)}
    {series.some(s=>s.right)&&rightTicks.map(({tick,fraction})=><text key={`r${tick}`} x={plotRight+6} y={plotBottom+4-fraction*plotHeight}>{rightLabels.label(tick)}</text>)}
    {ticks.map(x=><text key={x} x={xScale(x)} y={plotBottom+20} textAnchor="middle">{xTickText(x)}</text>)}
    <text x={plotLeft} y={12}>{widget.options?.yAxisLabel || series.filter(s=>!s.right).map(s=>s.unit).filter((unit,i,list)=>unit&&list.indexOf(unit)===i).join(" / ")}</text><text x={plotRight} y={12} textAnchor="end">{series.filter(s=>s.right).map(s=>s.unit).filter((unit,i,list)=>unit&&list.indexOf(unit)===i).join(" / ")}</text>
    <g clipPath={`url(#${unique})`}>{config.annotations?.map((annotation,i)=>{const at=data.position(annotation.x);return Number.isFinite(at)&&at>=minX&&at<=maxX?<g key={i}><title>{annotation.label}</title><line x1={xScale(at)} x2={xScale(at)} y1={plotTop-4} y2={plotBottom} stroke="var(--gamma-muted)" strokeDasharray="3 3"/><text x={xScale(at)+4} y={plotTop+10+i%3*12}>{annotation.label.slice(0,bounds.width<480?20:30)}</text></g>:null})}
    {series.map((entry,index)=>{
      let connected=false
      const path=entry.points.map(point=>{if(point.value===null){connected=false;return ""}const command=connected?"L":"M";connected=true;return `${command}${xScale(point.x)},${scale(point.value,entry.right)}`}).join(" ")
      const color=colorOf(index), unit=entry.unit==="percent"?"%":entry.unit||widget.unit
      return <g key={index} aria-label={entry.name}>{!bar&&<path d={path} fill="none" stroke={color} strokeWidth={seriesLineWidth(index, 0, widget.options?.lineWidth)}/>}{entry.points.slice(0,bar?100:1000).map((point,i)=>{
        if(point.value===null)return null
        const title=`${entry.name} · ${xText(point.x,true)} · ${formatMetric(point.value,unit,false,widget.options?.decimals)}`
        const stacked = isStacked && !entry.right ? stackOffsets.get(`${index}:${point.x}`) : undefined
        const y0 = scale(stacked ? stacked.y0 : 0, entry.right)
        const y1 = scale(stacked ? stacked.y1 : point.value, entry.right)
        const rawHeight = Math.abs(y1 - y0)
        const gapTrim = isStacked && rawHeight > 3 ? 1.5 : 0
        const rectTop = Math.min(y0, y1) + gapTrim / 2
        const rectHeight = Math.max(1, rawHeight - gapTrim)
        const filteredHere = isApplied(contextOf(entry, point))
        const props={onClick:()=>togglePoint(index,point),onFocus:()=>focusPoint(index,point),onKeyDown:(event:React.KeyboardEvent<SVGElement>)=>{if(event.key==="Enter"||event.key===" "){event.preventDefault();togglePoint(index,point)}},role:onContextChange?"button" as const:"img" as const,tabIndex:onContextChange?0:undefined,"aria-label":title,"data-record-mark":true,"data-record-filtered":filteredHere ? "true" : undefined,fill:color}
        return bar?<rect key={i} {...props} x={barXOf(point.x, index)} y={rectTop} width={barWidth} height={rectHeight} rx={barRadius} ry={barRadius}/>:<circle key={i} {...props} cx={xScale(point.x)} cy={y1} r={entry.points.length<80?2.5:1.5}/>
      })}</g>
    })}
    {staticLines.map(refLine => {
      const ly = scale(refLine.value, false)
      if (!Number.isFinite(ly) || ly < plotTop - 4 || ly > plotBottom + 4) return null
      return <g key={refLine.key} data-static-threshold="" pointerEvents="none">
        <line x1={plotLeft} x2={plotRight} y1={ly} y2={ly} stroke="var(--widget-background, var(--gamma-bg))" strokeWidth={3} strokeOpacity={0.7} />
        <line x1={plotLeft} x2={plotRight} y1={ly} y2={ly} stroke={refLine.color} strokeWidth={1.5} strokeDasharray={refLine.dashed ? "5 4" : undefined} />
        <text x={plotRight - 4} y={Math.max(plotTop + 9, ly - 4)} textAnchor="end" style={{ fill: refLine.color, fontSize: "12px", fontWeight: 600 }}>{refLine.label}</text>
      </g>
    })}</g>
  </svg>{current&&<ObservationTooltip id={tooltipId} anchor={current.anchor} anchorRect={anchorRect} preferSide avoidWidget pinned={current.pinned} options={readTooltipPlacement(widget.options)} onDismiss={()=>owner.dismiss()} onEnter={()=>owner.panelEnter()} onLeave={()=>owner.panelLeave()}>
    <div data-record-observation={current.point.x}><div className={tooltipStyles.plotTooltipTime}><span>{widget.options?.tooltipTitle || "Selected observation"}</span><span>{xText(current.point.x,true)}</span></div><div className={tooltipStyles.plotTooltipValues}><ul><li className={tooltipStyles.plotTooltipSelected}><i aria-hidden="true" style={{background:colorOf(current.seriesIndex)}}/><span>{series[current.seriesIndex].name}</span><strong>{formatMetric(current.point.value!,series[current.seriesIndex].unit==="percent"?"%":series[current.seriesIndex].unit||widget.unit,false,widget.options?.decimals)}</strong></li></ul></div>
      {contextFields.length>0&&<div className={tooltipStyles.tooltipLabels}><dl>{contextFields.slice(0,8).map(({column,value})=><div key={column.key}><dt>{column.label??column.key}: </dt><dd>{value===null?NO_DATA:contextText(value).length>128?`${contextText(value).slice(0,128)}…`:contextText(value)}</dd></div>)}</dl>{contextFields.length>8&&<small>Additional fields are available in the record.</small>}</div>}
      {!embedded && widget.options?.tooltipView && (
        <TooltipSubWidget
          view={widget.options.tooltipView}
          series={{
            name: series[current.seriesIndex].name,
            labels: contextOf(series[current.seriesIndex], current.point).labels ?? {},
            points: [],
          }}
          seriesIndex={current.seriesIndex}
          point={{ timestamp: Number.NaN, value: current.point.value }}
          unit={series[current.seriesIndex].unit === "percent" ? "%" : series[current.seriesIndex].unit || widget.unit}
          color={colorOf(current.seriesIndex)}
        />
      )}
      </div>
  </ObservationTooltip>}{widget.options?.showLegend!==false&&!identityTitle&&<div className={styles.legend} role="list" aria-label="Plotted series">{series.map((entry,index)=>{const label=legendNames[index];return <span key={index} role="listitem" title={label===entry.name?undefined:entry.name}><i style={{background:colorOf(index)}}/>{label===entry.name?label:<><span aria-hidden="true">{label}</span><span className={styles.srOnly}>{entry.name}</span></>}{entry.right?" (right axis)":""}</span>})}</div>}<WidgetFooterActions widget={widget} compare={<DashboardWindowProvider value={{}}><TimeWindowLens title={widget.title} series={lensSeries} unit={widget.unit} seriesUnits={data.series.slice(0,24).map(entry=>entry.unit==="percent"?"%":entry.unit||widget.unit)} maxSeries={24} decimals={widget.options?.decimals} zoom={zoom} onZoom={window=>setSelected({source:data,window})} onReset={()=>setSelected(undefined)} /></DashboardWindowProvider>} inspect={lensSeries} />
  {(frame.truncated||data.omitted>0||data.series.length>24||(bar&&series.some(s=>s.points.length>100)))&&<div className={styles.note}>{truncationNote(result)&&<span>{truncationNote(result)}</span>}{data.omitted>0&&<span>{data.omitted} observations have no x coordinate</span>}{data.series.length>24&&<span>{seriesShown(24, data.series.length)}</span>}{bar&&series.some(s=>s.points.length>100)&&<span>Showing first 100 points per series</span>}</div>}</div>
}
export const RecordLine=(props:WidgetRendererProps)=><RecordChart {...props}/>
export const RecordBar=(props:WidgetRendererProps)=><RecordChart {...props} bar/>
export function registerRecordChartPlugins(){
  for(const entry of [{id:"records-line",label:"Record line chart",render:RecordLine},{id:"records-bar",label:"Record bar chart",render:RecordBar}])if(!getWidgetDefinition("plugin",entry.id))registerWidgetPlugin({...entry,dataKind:"records",capabilities:{colorFallback:"series"},description:"Plot exact application records and authored historical datasets",configSchema,styleControls:["decimals"]})
}
