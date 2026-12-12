package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	AdReward  = 30 * time.Minute
	AdsPerDay = 4
	// AdOfferWithin keeps ads away from members: only an account whose membership ends this soon is offered one.
	AdOfferWithin = 24 * time.Hour
	// AdViewLifetime is how long after starting a view its completion is still accepted.
	AdViewLifetime = 10 * time.Minute
)

var ErrBadAdSignature = errors.New("ad callback signature does not match")

// AdProvider is the only thing the server knows about whoever shows the ad.
type AdProvider interface {
	// WatchURL returns the page where the user watches the ad for the view.
	WatchURL(view string) string
	// ParseCallback checks that the call came from the provider and reads which view it is about and whether it was watched to the end.
	ParseCallback(header http.Header, body []byte) (view string, completed bool, err error)
}

// FakeAdProvider stands in for an ad network: its page is served by this API and shows no real ad.
type FakeAdProvider struct {
	Secret []byte
	// BaseURL is where a browser reaches this API, such as http://127.0.0.1:8787.
	BaseURL string
}

func (p *FakeAdProvider) WatchURL(view string) string {
	return p.BaseURL + "/fake-ad?view=" + url.QueryEscape(view)
}

func (p *FakeAdProvider) Sign(body []byte) string {
	mac := hmac.New(sha256.New, p.Secret)
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func (p *FakeAdProvider) ParseCallback(header http.Header, body []byte) (string, bool, error) {
	if !hmac.Equal([]byte(header.Get(FakeSignatureHeader)), []byte(p.Sign(body))) {
		return "", false, ErrBadAdSignature
	}
	var event struct{ View, Status string }
	if err := json.Unmarshal(body, &event); err != nil {
		return "", false, err
	}
	return event.View, event.Status == "completed", nil
}

// newAdView names one started view. It carries the account and an expiry under a keyed check, so nothing is stored until it is rewarded.
func (s *Server) newAdView(userID int64, now time.Time) (string, error) {
	nonce, err := randomToken()
	if err != nil {
		return "", err
	}
	claim := fmt.Sprintf("%d.%d.%s", userID, now.Add(AdViewLifetime).Unix(), nonce[:32])
	return claim + "." + s.adViewCheck(claim), nil
}

func (s *Server) adViewCheck(claim string) string {
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write([]byte("ad-view:" + claim))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func (s *Server) readAdView(view string, now time.Time) (userID int64, nonce string, ok bool) {
	parts := strings.Split(view, ".")
	if len(parts) != 4 || !hmac.Equal([]byte(parts[3]), []byte(s.adViewCheck(strings.Join(parts[:3], ".")))) {
		return 0, "", false
	}
	userID, idErr := strconv.ParseInt(parts[0], 10, 64)
	expiresAt, expiryErr := strconv.ParseInt(parts[1], 10, 64)
	if idErr != nil || expiryErr != nil || now.Unix() >= expiresAt {
		return 0, "", false
	}
	return userID, parts[2], true
}

func startOfDay(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour)
}

// adOffer reports how many ads the account may still watch today and why not, if none.
func (s *Server) adOffer(user User, now time.Time) (left int, refusal string, err error) {
	if s.Ads == nil {
		return 0, "ads_unavailable", nil
	}
	watched, err := s.Store.AdRewardsSince(user.ID, startOfDay(now))
	if err != nil {
		return 0, "", err
	}
	left = max(AdsPerDay-watched, 0)
	switch {
	case user.MemberUntil.Sub(now) > AdOfferWithin:
		return left, "ads_not_offered", nil
	case left == 0:
		return 0, "ad_limit_reached", nil
	}
	return left, "", nil
}

func (s *Server) ads(w http.ResponseWriter, user User) {
	left, refusal, err := s.adOffer(user, s.Now())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available":      refusal == "",
		"left_today":     left,
		"reward_minutes": int(AdReward / time.Minute),
	})
}

var adRefusalStatus = map[string]int{
	"ads_unavailable":  http.StatusServiceUnavailable,
	"ads_not_offered":  http.StatusConflict,
	"ad_limit_reached": http.StatusTooManyRequests,
}

func (s *Server) startAd(w http.ResponseWriter, user User) {
	now := s.Now()
	_, refusal, err := s.adOffer(user, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	if refusal != "" {
		writeError(w, adRefusalStatus[refusal], refusal)
		return
	}
	view, err := s.newAdView(user.ID, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": s.Ads.WatchURL(view)})
}

// rewardAd applies one callback from the provider and returns the HTTP status that answers it.
func (s *Server) rewardAd(header http.Header, body []byte) int {
	if s.Ads == nil {
		return http.StatusNotFound
	}
	view, completed, err := s.Ads.ParseCallback(header, body)
	if err != nil {
		return http.StatusUnauthorized
	}
	if !completed {
		return http.StatusNoContent
	}
	now := s.Now()
	userID, nonce, valid := s.readAdView(view, now)
	if !valid {
		return http.StatusNotFound
	}
	rewarded, err := s.Store.RewardAdView(userID, "ad:"+nonce, AdReward, AdsPerDay, startOfDay(now), now)
	if err != nil {
		return http.StatusInternalServerError
	}
	if !rewarded {
		return http.StatusConflict
	}
	return http.StatusNoContent
}

func (s *Server) adCallback(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	w.WriteHeader(s.rewardAd(r.Header, body))
}

func (s *Server) fakeAd(w http.ResponseWriter, r *http.Request, complete bool) {
	provider, isFake := s.Ads.(*FakeAdProvider)
	view := r.URL.Query().Get("view")
	if _, _, valid := s.readAdView(view, s.Now()); !isFake || !valid {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	minutes := int(AdReward / time.Minute)
	if !complete {
		fmt.Fprintf(w, fakeAdHTML, minutes, url.QueryEscape(view))
		return
	}
	body, _ := json.Marshal(map[string]string{"view": view, "status": "completed"})
	switch status := s.rewardAd(http.Header{FakeSignatureHeader: {provider.Sign(body)}}, body); status {
	case http.StatusNoContent:
		fmt.Fprintf(w, fakeAdDoneHTML, minutes)
	case http.StatusConflict:
		fmt.Fprint(w, fakeAdLimitHTML)
	default:
		w.WriteHeader(status)
	}
}

const fakeAdHTML = `<!doctype html><html lang="zh-Hans"><head>` + fakePayStyle + `<title>测试广告</title></head><body>
<h1>测试广告</h1>
<p id="offer">看完这一个广告，获得 %d 分钟会员。只有你主动点了才会出现广告。</p>
<p><small>这是替身广告页，没有真的广告。几秒后可以点完成。</small></p>
<form method="post" action="/fake-ad/complete?view=%s"><button id="finish" type="submit" disabled>广告播放中…</button></form>
<script>setTimeout(function () { var b = document.getElementById("finish"); b.disabled = false; b.textContent = "看完了"; }, 2000);</script>
</body></html>`

const fakeAdDoneHTML = `<!doctype html><html lang="zh-Hans"><head>` + fakePayStyle + `<title>已获得会员时长</title></head><body>
<h1 id="rewarded">已获得 %d 分钟会员</h1>
<p>回到扩展即可看到剩余时长。</p>
</body></html>`

const fakeAdLimitHTML = `<!doctype html><html lang="zh-Hans"><head>` + fakePayStyle + `<title>今天的次数用完了</title></head><body>
<h1 id="limit">今天的次数用完了</h1>
<p>这一次没有奖励，明天可以再来。</p>
</body></html>`
