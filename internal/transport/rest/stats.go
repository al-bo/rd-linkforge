package rest

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/al-bo/rd-linkforge/internal/click"
	"github.com/al-bo/rd-linkforge/internal/transport"
)

type bucketResponse struct {
	Start  time.Time `json:"start"`
	Clicks int64     `json:"clicks"`
}

type linkStatsResponse struct {
	Code        string            `json:"code"`
	Granularity click.Granularity `json:"granularity"`
	Buckets     []bucketResponse  `json:"buckets"`
}

type topLinkResponse struct {
	Code   string `json:"code"`
	Clicks int64  `json:"clicks"`
}

type topStatsResponse struct {
	Items []topLinkResponse `json:"items"`
}

func (s *Server) parseWindow(q url.Values) (click.Window, error) {
	var to time.Time
	var err error
	if q.Has("to") {
		to, err = time.Parse(time.RFC3339, q.Get("to"))
		if err != nil {
			return click.Window{}, errors.New("to must be an RFC3339 timestamp")
		}
	} else {
		to = s.clock()
	}

	from := to.Add(-24 * time.Hour)
	if q.Has("from") {
		from, err = time.Parse(time.RFC3339, q.Get("from"))
		if err != nil {
			return click.Window{}, errors.New("from must be an RFC3339 timestamp")
		}
	}
	if !from.Before(to) {
		return click.Window{}, errors.New("from must be earlier than to")
	}

	return click.Window{From: from.UTC(), To: to.UTC()}, nil
}

func (s *Server) parseStatsQuery(r *http.Request) (url.Values, click.Window, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, click.Window{}, errors.New("invalid query parameters")
	}
	window, err := s.parseWindow(q)
	return q, window, err
}

func (s *Server) handleLinkStats(w http.ResponseWriter, r *http.Request) {
	q, window, err := s.parseStatsQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}

	granularity := click.GranularityHour
	if q.Has("granularity") {
		granularity = click.Granularity(q.Get("granularity"))
		if granularity != click.GranularityHour && granularity != click.GranularityDay {
			writeError(w, http.StatusBadRequest, "validation_failed", "granularity must be hour or day")
			return
		}
	}

	resolved, err := s.resolveOwnedLink(r)
	if err != nil {
		s.writeLinkError(w, r, err)
		return
	}

	buckets, err := s.statistic.Series(r.Context(), resolved.Code, window, granularity)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "get link statistics", transport.ErrorAttr(err))
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}

	resp := linkStatsResponse{
		Code:        resolved.Code,
		Granularity: granularity,
		Buckets:     make([]bucketResponse, len(buckets)),
	}
	for i, b := range buckets {
		resp.Buckets[i] = bucketResponse{Start: b.Start.UTC(), Clicks: b.Clicks}
	}

	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTopStats(w http.ResponseWriter, r *http.Request) {
	q, window, err := s.parseStatsQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_failed", err.Error())
		return
	}
	for key, values := range q {
		if len(values) != 1 || (key != "n" && key != "from" && key != "to") {
			writeError(w, http.StatusBadRequest, "validation_failed", "expected only n, from and to, each at most once")
			return
		}
	}

	n := 10
	if q.Has("n") {
		n, err = strconv.Atoi(q.Get("n"))
		if err != nil || n < 1 || n > 100 {
			writeError(w, http.StatusBadRequest, "validation_failed", "n must be an integer between 1 and 100")
			return
		}
	}

	totals, err := s.statistic.Top(r.Context(), window, n)
	if err != nil {
		s.logger.ErrorContext(r.Context(), "get top links", transport.ErrorAttr(err))
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}

	resp := topStatsResponse{Items: make([]topLinkResponse, len(totals))}
	for i, total := range totals {
		resp.Items[i] = topLinkResponse{Code: total.Code, Clicks: total.Clicks}
	}

	writeJSON(w, http.StatusOK, resp)
}
