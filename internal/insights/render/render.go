package render

import (
	"fmt"
	"sort"
	"strings"
)

// Render draws a dashboard (or single chart when req.WidgetID is set) into a
// crisp Gamma-styled PNG or SVG using pure Go with zero browser dependencies.
func Render(doc Dashboard, req Request) (*Result, error) {
	theme := ThemeFor(req.Theme)
	scale := req.Scale
	if scale != 2 {
		scale = 1
	}
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "png"
	}
	svgMode := format == "svg"

	plan := computeLayout(doc, req)
	canvas, err := NewCanvas(plan.cssWidth, plan.cssHeight, scale, svgMode)
	if err != nil {
		return nil, err
	}
	defer canvas.Close()

	// Canvas background: subtle Gamma page backdrop so cards pop cleanly.
	bgCol := theme.Page
	if req.WidgetID != "" {
		bgCol = theme.Bg
	}
	canvas.FillBackground(bgCol)

	if plan.showHeader {
		drawDashboardHeader(canvas, theme, doc, req, plan.headerRect)
	}

	rendered := make([]RenderedWidget, 0, len(plan.widgets))
	for _, pw := range plan.widgets {
		state, fidelity, drawn := drawWidgetCard(canvas, theme, pw.widget, pw.rect)
		rendered = append(rendered, RenderedWidget{
			ID:            pw.widget.ID,
			Kind:          pw.widget.Kind(),
			State:         state,
			Fidelity:      fidelity,
			DrawnElements: drawn,
			Bounds: WidgetBounds{
				X:      int(pw.rect.X),
				Y:      int(pw.rect.Y),
				Width:  int(pw.rect.W),
				Height: int(pw.rect.H),
			},
		})
	}

	var data []byte
	mime := "image/png"
	if svgMode {
		data = canvas.EncodeSVG()
		mime = "image/svg+xml"
	} else {
		data, err = canvas.EncodePNG()
		if err != nil {
			return nil, fmt.Errorf("encode native PNG: %w", err)
		}
	}

	pxW, pxH := plan.cssWidth, plan.cssHeight
	if !svgMode {
		pxW, pxH = canvas.PixelSize()
	}

	return &Result{
		Data:        data,
		MIMEType:    mime,
		Format:      format,
		PixelWidth:  pxW,
		PixelHeight: pxH,
		CSSWidth:    plan.cssWidth,
		CSSHeight:   plan.cssHeight,
		Widgets:     rendered,
	}, nil
}

func drawDashboardHeader(c *Canvas, t Theme, doc Dashboard, req Request, r Rect) {
	// The page heading: the name, then what is on it, over one hairline.
	c.DrawLine(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, 1, t.Border, "solid")

	rightX := r.X + r.W
	pillY := r.Y + 12

	// Right-aligned range pill.
	rangeText := strings.TrimSpace(req.RangeLabel)
	if rangeText == "" {
		rangeText = strings.TrimSpace(doc.TimeRange)
	}
	if rangeText != "" {
		st := TextStyle{Family: FontRegular, Size: smallTextSize, Color: t.Ink, Align: AlignLeft}
		pw := c.MeasureText(rangeText, st)
		c.DrawText(rangeText, rightX-pw, pillY+13.5, st)
		rightX -= pw + 16
	}

	// Right-aligned attention pills.
	if att := req.Attention; att != nil && r.W >= 540 {
		if att.Failed > 0 {
			rightX -= drawStatusPill(c, t, rightX, pillY+1, fmt.Sprintf("%d failed", att.Failed), "critical", true) + 14
		}
		if att.Critical > 0 {
			rightX -= drawStatusPill(c, t, rightX, pillY+1, fmt.Sprintf("%d critical", att.Critical), "critical", true) + 14
		}
		if att.Warning > 0 {
			rightX -= drawStatusPill(c, t, rightX, pillY+1, fmt.Sprintf("%d warning", att.Warning), "warning", true) + 14
		}
		if att.Stale > 0 {
			rightX -= drawStatusPill(c, t, rightX, pillY+1, fmt.Sprintf("%d stale", att.Stale), "warning", true) + 14
		}
		if att.Critical == 0 && att.Warning == 0 && att.Failed == 0 && att.Stale == 0 && att.Checked > 0 {
			rightX -= drawStatusPill(c, t, rightX, pillY+1, fmt.Sprintf("%d OK", att.Checked), "ok", true) + 14
		}
	}

	// Title.
	title := strings.TrimSpace(doc.Title)
	if title == "" {
		title = doc.ID
	}
	titleStyle := TextStyle{Family: FontName, Size: 26.0, Color: t.Ink, Align: AlignLeft}
	titleW := max(80.0, rightX-r.X-18)
	c.DrawText(c.TruncateText(title, titleW, titleStyle), r.X, r.Y+27, titleStyle)

	// Sub-line: description and/or active variable chips.
	subY := r.Y + 46
	curX := r.X
	if doc.Description != "" && r.W >= 640 {
		descStyle := TextStyle{Family: FontRegular, Size: 11.2, Color: t.Muted, Align: AlignLeft}
		c.DrawText(c.TruncateText(doc.Description, r.W-34, descStyle), curX, subY, descStyle)
		subY += 21
	}
	if len(req.Variables) > 0 && subY <= r.Y+r.H-4 {
		keys := make([]string, 0, len(req.Variables))
		for k := range req.Variables {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		varStyle := TextStyle{Family: FontMono, Size: smallTextSize, Color: t.Muted, Align: AlignLeft}
		for _, k := range keys {
			chip := k + "=" + req.Variables[k]
			cw := c.MeasureText(chip, varStyle) + 12
			if curX+cw > r.X+r.W-16 {
				break
			}
			c.FillRect(curX, subY-12, cw, 17, t.Surface2)
			c.DrawText(chip, curX+6, subY-0.5, varStyle)
			curX += cw + 6
		}
	}
}
