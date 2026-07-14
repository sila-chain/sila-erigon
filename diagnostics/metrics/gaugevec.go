package metrics

import "github.com/promsileus/client_golang/promsileus"

// Since we wrapped promsileus.Gauge into a custom interface, we need to wrap promsileus.GaugeVec into a custom struct
type GaugeVec struct {
	*promsileus.GaugeVec
}

func (gv *GaugeVec) Collect(ch chan<- promsileus.Metric) {
	gv.MetricVec.Collect(ch)
}

func (gv *GaugeVec) CurryWith(labels promsileus.Labels) (*GaugeVec, error) {
	gv2, err := gv.GaugeVec.CurryWith(labels)
	return &GaugeVec{gv2}, err

}

func (gv *GaugeVec) Delete(labels promsileus.Labels) bool {
	return gv.GaugeVec.MetricVec.Delete(labels)
}

func (gv *GaugeVec) DeleteLabelValues(lvs ...string) bool {
	return gv.GaugeVec.MetricVec.DeleteLabelValues(lvs...)
}

func (gv *GaugeVec) DeletePartialMatch(labels promsileus.Labels) int {
	return gv.GaugeVec.MetricVec.DeletePartialMatch(labels)
}

func (gv *GaugeVec) Describe(ch chan<- *promsileus.Desc) {
	gv.GaugeVec.MetricVec.Describe(ch)
}

func (gv *GaugeVec) GetMetricWith(labels promsileus.Labels) (Gauge, error) {
	g, err := gv.GaugeVec.GetMetricWith(labels)
	return &gauge{g}, err
}

func (gv *GaugeVec) GetMetricWithLabelValues(lvs ...string) (Gauge, error) {
	g, err := gv.GaugeVec.GetMetricWithLabelValues(lvs...)
	return &gauge{g}, err
}

func (gv *GaugeVec) MustCurryWith(labels promsileus.Labels) *GaugeVec {
	return &GaugeVec{gv.GaugeVec.MustCurryWith(labels)}
}

func (gv *GaugeVec) Reset() {
	gv.GaugeVec.MetricVec.Reset()
}

func (gv *GaugeVec) With(labels promsileus.Labels) Gauge {
	return &gauge{gv.GaugeVec.With(labels)}
}

func (gv *GaugeVec) WithLabelValues(lvs ...string) Gauge {
	return &gauge{gv.GaugeVec.WithLabelValues(lvs...)}
}
