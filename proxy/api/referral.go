package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	ReferralRewardDays = 7
	// ReferralRewardsPerWindow is how many friends an inviter is rewarded for within ReferralWindow.
	ReferralRewardsPerWindow = 10
	ReferralWindow           = 30 * 24 * time.Hour
)

func (s *Server) referralTerms() ReferralTerms {
	return ReferralTerms{
		ActivationBytes:  s.ReferralActivationBytes,
		Reward:           ReferralRewardDays * 24 * time.Hour,
		RewardsPerWindow: ReferralRewardsPerWindow,
		Window:           ReferralWindow,
	}
}

// inviteCode is the account number with a keyed check, so a code needs no column and cannot be made up.
func (s *Server) inviteCode(userID int64) string {
	number := strings.ToUpper(strconv.FormatInt(userID, 36))
	return number + "-" + s.inviteCheck(number)
}

func (s *Server) inviteCheck(number string) string {
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write([]byte("invite:" + number))
	return strings.ToUpper(hex.EncodeToString(mac.Sum(nil))[:6])
}

func (s *Server) inviterOf(code string) (userID int64, ok bool) {
	number, check, found := strings.Cut(strings.ToUpper(strings.TrimSpace(code)), "-")
	if !found || !hmac.Equal([]byte(check), []byte(s.inviteCheck(number))) {
		return 0, false
	}
	userID, err := strconv.ParseInt(number, 36, 64)
	return userID, err == nil
}

func (s *Server) referral(w http.ResponseWriter, user User) {
	summary, err := s.Store.ReferralSummary(user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	code := s.inviteCode(user.ID)
	answer := map[string]any{
		"code":           code,
		"invited":        summary.Invited,
		"rewarded":       summary.Rewarded,
		"reward_days":    ReferralRewardDays,
		"earned_seconds": summary.EarnedSeconds,
	}
	if s.PublicURL != "" {
		answer["link"] = s.PublicURL + invitePagePrefix + code
	}
	writeJSON(w, http.StatusOK, answer)
}

const invitePagePrefix = "/i/"

// invitePage is where an invite link lands. The extension reads the code from the address, so the page only has to explain.
func (s *Server) invitePage(w http.ResponseWriter, code string) {
	inviterID, valid := s.inviterOf(code)
	if !valid {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, invitePageHTML, ReferralRewardDays, html.EscapeString(s.inviteCode(inviterID)))
}

const invitePageHTML = `<!doctype html><html lang="zh-Hans"><head>` + fakePayStyle + `<title>朋友邀请你用归途</title></head><body>
<h1>朋友邀请你用归途</h1>
<p id="offer">在海外看国内视频、听国内音乐。用这个邀请码注册，并且真的用上之后，你和朋友各得 %d 天会员。</p>
<p>邀请码：<strong id="code">%s</strong></p>
<ol>
<li>安装归途浏览器扩展。</li>
<li>打开扩展，邀请码已经替你填好；没有的话，把上面的邀请码填进去。</li>
<li>先点一键检测，看看在你这里哪些能用。</li>
</ol>
<p><small>不用就没有奖励，也没有任何费用。</small></p>
</body></html>`
