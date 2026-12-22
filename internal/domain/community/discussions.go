package community

import (
	"context"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/labstack/echo/v5"

	"lms/internal/actor"
	"lms/internal/compat"
	"lms/internal/document"
	"lms/internal/domain/access"
	"lms/internal/domain/common"
	"lms/internal/domain/notify"
	"lms/internal/hooks"
	"lms/internal/model"
	"lms/internal/platform"
	"lms/internal/store"
)

const (
	topicDT = "Discussion Topic"
	replyDT = "Discussion Reply"
)

var profileFields = []string{"first_name", "last_name", "full_name", "name", "username", "user_image", "bio", "headline",
	"language", "cover_image", "open_to", "linkedin", "github", "twitter", "creation"}

func registerProfile(p *platform.Platform) {
	p.Methods.Add("lms.lms.api.get_profile_details", func(c *echo.Context, a compat.Args) (any, error) {
		return profileDetails(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.api.get_announcements", func(c *echo.Context, a compat.Args) (any, error) {
		return announcements(common.Ctx(c), p, a.String("batch"))
	})
}

func profileDetails(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	username, ok := a["username"].(string)
	if !ok || strings.TrimSpace(username) == "" {
		return nil, compat.Validation("Username is required.")
	}
	username = strings.TrimSpace(username)
	ac := actor.From(ctx)
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "User", Fields: profileFields,
		Filters: store.Eq(map[string]any{"username": username}), Limit: 1})
	if err != nil {
		return nil, err
	}
	var details document.Doc
	if len(rows) > 0 {
		details = rows[0]
	}
	// Refuse before the not-found check so a caller without an LMS role cannot enumerate usernames.
	own := details != nil && details.Name() == ac.User
	if !own && !hasLMSRole(ac) {
		return nil, compat.Permission("User does not have permission to access this user's profile details.")
	}
	if details == nil {
		return nil, compat.NotFound("User %s not found", username)
	}
	roles, err := userRoles(ctx, q, details.Name())
	if err != nil {
		return nil, err
	}
	isModerator := common.UserHasRole(ctx, q, ac.User, common.RoleModerator)
	if !own && !isModerator {
		roles = slices.DeleteFunc(roles, func(r string) bool { return !slices.Contains(lmsRoles, r) })
	}
	details["roles"] = roles
	stats, err := profileStats(ctx, p, details.Name())
	if err != nil {
		return nil, err
	}
	details["stats"] = stats
	taught, err := profileTaughtCourses(ctx, q, details.Name())
	if err != nil {
		return nil, err
	}
	details["taught_courses"] = taught
	if own || isModerator {
		enrolled, err := profileEnrolledCourses(ctx, q, details.Name())
		if err != nil {
			return nil, err
		}
		details["enrolled_courses"] = enrolled
	}
	return details, nil
}

func profileStats(ctx context.Context, p *platform.Platform, member string) (map[string]int64, error) {
	queries := map[string]string{
		"courses_enrolled":  `SELECT count(*) FROM lms_enrollment WHERE member = $1`,
		"courses_completed": `SELECT count(*) FROM lms_enrollment WHERE member = $1 AND progress::text LIKE '%100%'`,
		"batches_enrolled":  `SELECT count(*) FROM lms_batch_enrollment WHERE member = $1`,
		"certificates":      `SELECT count(*) FROM lms_certificate WHERE member = $1`,
		"badges":            `SELECT count(*) FROM lms_badge_assignment WHERE member = $1`,
		"courses_taught":    `SELECT count(DISTINCT ci.parent) FROM course_instructor ci JOIN lms_course c ON ci.parent = c.name WHERE ci.instructor = $1 AND c.published = 1`,
	}
	stats := make(map[string]int64, len(queries))
	for k, sql := range queries {
		n, err := count(ctx, p, sql, member)
		if err != nil {
			return nil, err
		}
		stats[k] = n
	}
	return stats, nil
}

func profileTaughtCourses(ctx context.Context, q store.DB, member string) ([]map[string]any, error) {
	rows, err := q.Query(ctx, `SELECT c.name, c.title, c.image, c.short_introduction
		FROM course_instructor ci
		JOIN lms_course c ON ci.parent = c.name
		WHERE ci.instructor = $1 AND c.published = 1
		GROUP BY c.name, c.title, c.image, c.short_introduction, c.published_on
		ORDER BY c.published_on DESC NULLS LAST
		LIMIT 6`, member)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var name, title, image, intro *string
		if err := rows.Scan(&name, &title, &image, &intro); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"name":               derefStr(name),
			"title":              derefStr(title),
			"image":              derefStr(image),
			"short_introduction": derefStr(intro),
		})
	}
	return out, rows.Err()
}

func profileEnrolledCourses(ctx context.Context, q store.DB, member string) ([]map[string]any, error) {
	rows, err := q.Query(ctx, `SELECT c.name, c.title, c.image, coalesce(e.progress, 0)
		FROM lms_enrollment e
		JOIN lms_course c ON e.course = c.name
		WHERE e.member = $1
		ORDER BY e.modified DESC
		LIMIT 6`, member)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var name, title, image *string
		var progress float64
		if err := rows.Scan(&name, &title, &image, &progress); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"name":     derefStr(name),
			"title":    derefStr(title),
			"image":    derefStr(image),
			"progress": progress,
		})
	}
	return out, rows.Err()
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// userRoles ports frappe.get_roles(user): Has Role rows plus the automatic roles.
func userRoles(ctx context.Context, q store.DB, user string) ([]string, error) {
	roles := common.RolesOf(ctx, q, user)
	if user == "Guest" {
		return []string{"Guest"}, nil
	}
	if user == "Administrator" {
		return []string{"Administrator", "All", "Guest"}, nil
	}
	return append(roles, "All", "Guest"), nil
}

func announcements(ctx context.Context, p *platform.Platform, batch string) (any, error) {
	ac := actor.From(ctx)
	q := p.Model.DB(ctx)
	student, err := count(ctx, p, `SELECT count(*) FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, batch, ac.User)
	if err != nil {
		return nil, err
	}
	if student == 0 && !ac.HasAnyRole(common.RoleModerator, common.RoleEvaluator) {
		return nil, compat.Permission("You do not have permission to access announcements for this batch.")
	}
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: "Communication",
		Fields:  []string{"subject", "content", "recipients", "cc", "communication_date", "sender", "sender_full_name"},
		Filters: store.Eq(map[string]any{"reference_doctype": "LMS Batch", "reference_name": batch}), OrderBy: "communication_date desc"})
	if err != nil {
		return nil, err
	}
	var senders []string
	for _, r := range rows {
		senders = append(senders, r.Str("sender"))
	}
	users := common.UserFields(ctx, p, senders, "name", "user_image")
	for _, r := range rows {
		r["image"] = nil
		if u, ok := users[r.Str("sender")]; ok {
			r["image"] = u["user_image"]
		}
	}
	return rows, nil
}

// ---- discussions ----

func registerDiscussions(p *platform.Platform) {
	p.Methods.Add("lms.lms.utils.get_discussion_topics", func(c *echo.Context, a compat.Args) (any, error) {
		return discussionTopics(common.Ctx(c), p, a)
	})
	p.Methods.Add("lms.lms.utils.get_discussion_replies", func(c *echo.Context, a compat.Args) (any, error) {
		return discussionReplies(common.Ctx(c), p, a.String("topic"))
	})
	p.Hooks.On(replyDT, hooks.Validate, func(hc *hooks.Ctx) error { return validateDiscussionReply(p, hc) })
	p.Hooks.On(replyDT, hooks.AfterInsert, func(hc *hooks.Ctx) error { return handleNotifications(p, hc) })
	// Realtime events the SPA listens to (Discussions.vue / DiscussionReplies.vue).
	p.Hooks.On(topicDT, hooks.AfterCommit, func(hc *hooks.Ctx) error {
		if hc.IsNew {
			d := hc.Doc
			p.RT.PublishDoc(d.Str("reference_doctype"), d.Str("reference_docname"), "new_discussion_topic", d)
			p.RT.PublishAll("new_discussion_topic", d)
		}
		return nil
	})
	p.Hooks.On(replyDT, hooks.AfterCommit, func(hc *hooks.Ctx) error {
		event := "update_message"
		if hc.IsNew {
			event = "publish_message"
		}
		p.RT.PublishAll(event, replyEvent(hc.Doc))
		return nil
	})
	p.Hooks.On(replyDT, hooks.AfterDelete, func(hc *hooks.Ctx) error {
		data := replyEvent(hc.Doc)
		model.AfterCommit(hc.Ctx, func() { p.RT.PublishAll("delete_message", data) })
		return nil
	})
}

func replyEvent(d document.Doc) map[string]any {
	return map[string]any{"topic": d.Str("topic"), "name": d.Name(), "reply": d["reply"], "owner": d["owner"]}
}

// canAccessTopic ports utils.can_access_topic.
func canAccessTopic(ctx context.Context, p *platform.Platform, user, doctype, docname string) bool {
	q := p.Model.DB(ctx)
	switch doctype {
	case "Course Lesson":
		course := document.ToString(mustValue(ctx, p, "Course Lesson", docname, "course"))
		return common.IsEnrolled(ctx, q, course, user) || access.CanModifyCourse(ctx, q, course, user)
	case "LMS Batch":
		n, _ := count(ctx, p, `SELECT count(*) FROM lms_batch_enrollment WHERE batch = $1 AND member = $2`, docname, user)
		return n > 0 || access.CanModifyBatch(ctx, q, docname, user)
	}
	return true
}

func mustValue(ctx context.Context, p *platform.Platform, doctype, name, field string) any {
	v, _ := p.Store.Value(ctx, p.Model.DB(ctx), doctype, name, field)
	return v
}

func userBrief(ctx context.Context, p *platform.Platform, users []string) map[string]document.Doc {
	return common.UserFields(ctx, p, users, "name", "full_name", "user_image")
}

func briefOf(m map[string]document.Doc, user string) any {
	u, ok := m[user]
	if !ok {
		return nil
	}
	return document.Doc{"full_name": u["full_name"], "user_image": u["user_image"]}
}

func discussionTopics(ctx context.Context, p *platform.Platform, a compat.Args) (any, error) {
	user := userOf(ctx)
	doctype, docname := a.String("doctype"), a.String("docname")
	if !canAccessTopic(ctx, p, user, doctype, docname) {
		return nil, compat.Validation("You are not authorized to view the discussion topics for this item.")
	}
	q := p.Model.DB(ctx)
	ref := store.Eq(map[string]any{"reference_doctype": doctype, "reference_docname": docname})
	if a.Bool("single_thread") {
		rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: topicDT, Fields: []string{"name"}, Filters: ref, Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(rows) > 0 {
			return rows[0], nil
		}
		// create_discussion_topic: doc.insert() with the caller's permissions.
		return p.Model.Insert(ctx, document.Doc{"doctype": topicDT, "title": docname, "reference_doctype": doctype, "reference_docname": docname})
	}
	topics, err := p.Store.List(ctx, q, store.ListQuery{Doctype: topicDT, Fields: []string{"name", "title", "owner", "creation", "modified"},
		Filters: ref, OrderBy: "creation desc"})
	if err != nil {
		return nil, err
	}
	if len(topics) == 0 {
		return topics, nil
	}
	names := make([]string, len(topics))
	owners := make([]string, len(topics))
	for i, t := range topics {
		names[i], owners[i] = t.Name(), t.Str("owner")
	}
	counts := map[string]int64{}
	rs, err := q.Query(ctx, `SELECT topic, count(*) FROM discussion_reply WHERE topic = ANY($1) GROUP BY topic`, names)
	if err != nil {
		return nil, err
	}
	for rs.Next() {
		var t string
		var n int64
		if err := rs.Scan(&t, &n); err != nil {
			rs.Close()
			return nil, err
		}
		counts[t] = n
	}
	rs.Close()
	users := userBrief(ctx, p, owners)
	for _, t := range topics {
		t["user"] = briefOf(users, t.Str("owner"))
		// The first reply is the question body, so answers = replies - 1.
		t["reply_count"] = max(counts[t.Name()]-1, 0)
	}
	return topics, nil
}

func discussionReplies(ctx context.Context, p *platform.Platform, topic string) (any, error) {
	q := p.Model.DB(ctx)
	rows, err := p.Store.List(ctx, q, store.ListQuery{Doctype: topicDT, Fields: []string{"reference_doctype", "reference_docname"},
		Filters: store.Eq(map[string]any{"name": topic}), Limit: 1})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		// Python dereferences None here and fails; answer with a clean refusal instead.
		return nil, compat.Validation("You are not authorized to view the discussion replies for this topic.")
	}
	t := rows[0]
	if !canAccessTopic(ctx, p, userOf(ctx), t.Str("reference_doctype"), t.Str("reference_docname")) {
		return nil, compat.Validation("You are not authorized to view the discussion replies for this topic.")
	}
	replies, err := p.Store.List(ctx, q, store.ListQuery{Doctype: replyDT, Fields: []string{"name", "owner", "creation", "modified", "reply"},
		Filters: store.Eq(map[string]any{"topic": topic}), OrderBy: "creation asc"})
	if err != nil {
		return nil, err
	}
	owners := make([]string, len(replies))
	for i, r := range replies {
		owners[i] = r.Str("owner")
	}
	users := userBrief(ctx, p, owners)
	for _, r := range replies {
		r["user"] = briefOf(users, r.Str("owner"))
	}
	return replies, nil
}

func topicOf(ctx context.Context, p *platform.Platform, name string) document.Doc {
	rows, _ := p.Store.List(ctx, p.Model.DB(ctx), store.ListQuery{Doctype: topicDT,
		Fields:  []string{"name", "reference_doctype", "reference_docname", "owner", "title"},
		Filters: store.Eq(map[string]any{"name": name}), Limit: 1})
	if len(rows) == 0 {
		return nil
	}
	return rows[0]
}

// validateDiscussionReply ports utils.validate_discussion_reply.
func validateDiscussionReply(p *platform.Platform, hc *hooks.Ctx) error {
	ctx := hc.Ctx
	topic := topicOf(ctx, p, hc.Doc.Str("topic"))
	if topic == nil {
		return compat.Validation("Could not find Discussion Topic %s", hc.Doc.Str("topic"))
	}
	user := hc.Actor.User
	q := p.Model.DB(ctx)
	name := topic.Str("reference_docname")
	switch topic.Str("reference_doctype") {
	case "Course Lesson":
		if ok, _ := p.Store.Exists(ctx, q, "Course Lesson", name); !ok {
			return compat.Validation("The lesson does not exist.")
		}
		if common.UserHasRole(ctx, q, user, common.RoleModerator) || common.UserHasRole(ctx, q, user, common.RoleInstructor) {
			return nil
		}
		course := document.ToString(mustValue(ctx, p, "Course Lesson", name, "course"))
		if !common.IsEnrolled(ctx, q, course, user) {
			return compat.Validation("You do not have access to this course.")
		}
	case "LMS Batch":
		if ok, _ := p.Store.Exists(ctx, q, "LMS Batch", name); !ok {
			return compat.Validation("The batch does not exist.")
		}
		if common.UserHasRole(ctx, q, user, common.RoleModerator) || common.UserHasRole(ctx, q, user, common.RoleEvaluator) {
			return nil
		}
		n, err := count(ctx, p, `SELECT count(*) FROM lms_batch_enrollment WHERE member = $1 AND batch = $2`, user, name)
		if err != nil {
			return err
		}
		if n == 0 {
			return compat.Validation("You do not have access to this batch.")
		}
	}
	return nil
}

var mentionRE = regexp.MustCompile(`<span[^>]*class="mention"[^>]*data-id="([^"]+)"`)

// extractMentions ports frappe.desk.notifications.extract_mentions.
func extractMentions(txt string) []string {
	var out []string
	for _, m := range mentionRE.FindAllStringSubmatch(txt, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// lessonIndex ports get_lesson_index ("chapter-lesson", default "1-1").
func lessonIndex(ctx context.Context, p *platform.Platform, lesson string) string {
	var lidx, cidx int64
	var chapter string
	q := p.Model.DB(ctx)
	if q.QueryRow(ctx, `SELECT idx, parent FROM lesson_reference WHERE lesson = $1 LIMIT 1`, lesson).Scan(&lidx, &chapter) != nil {
		return "1-1"
	}
	if q.QueryRow(ctx, `SELECT idx FROM chapter_reference WHERE chapter = $1 LIMIT 1`, chapter).Scan(&cidx) != nil {
		return "1-1"
	}
	return fmt.Sprintf("%d-%d", cidx, lidx)
}

func pluck(ctx context.Context, p *platform.Platform, sqlStr string, args ...any) []string {
	rs, err := p.Model.DB(ctx).Query(ctx, sqlStr, args...)
	if err != nil {
		return nil
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var s *string
		if rs.Scan(&s) == nil && s != nil {
			out = append(out, *s)
		}
	}
	return out
}

type topicTarget struct {
	subject, link, title string
	users                []string
}

// notificationTarget ports get_course/batch_details_for_notification.
func notificationTarget(ctx context.Context, p *platform.Platform, topic document.Doc) topicTarget {
	name := topic.Str("reference_docname")
	if topic.Str("reference_doctype") == "Course Lesson" {
		course := document.ToString(mustValue(ctx, p, "Course Lesson", name, "course"))
		title := document.ToString(mustValue(ctx, p, "LMS Course", course, "title"))
		users := append([]string{topic.Str("owner")},
			pluck(ctx, p, `SELECT instructor FROM course_instructor WHERE parent = $1 AND parenttype = 'LMS Course' ORDER BY idx`, course)...)
		return topicTarget{
			subject: fmt.Sprintf("New reply on the topic %s in course %s", topic.Str("title"), title),
			link:    common.LMSRoute(p, "courses/"+course+"/learn/"+lessonIndex(ctx, p, name)),
			title:   topic.Str("title"), users: users,
		}
	}
	title := document.ToString(mustValue(ctx, p, "LMS Batch", name, "title"))
	users := pluck(ctx, p, `SELECT instructor FROM course_instructor WHERE parent = $1 AND parenttype = 'LMS Batch' ORDER BY idx`, name)
	users = append(users, pluck(ctx, p, `SELECT member FROM lms_batch_enrollment WHERE batch = $1 ORDER BY creation`, name)...)
	return topicTarget{
		subject: fmt.Sprintf("New comment in batch %s", title),
		link:    common.LMSRoute(p, "batches/"+name+"#discussions"),
		title:   title, users: users,
	}
}

// handleNotifications ports utils.handle_notifications (after_insert of Discussion Reply).
func handleNotifications(p *platform.Platform, hc *hooks.Ctx) error {
	ctx, d := hc.Ctx, hc.Doc
	topic := topicOf(ctx, p, d.Str("topic"))
	if topic == nil {
		return nil
	}
	refDT := topic.Str("reference_doctype")
	if refDT != "Course Lesson" && refDT != "LMS Batch" {
		return nil
	}
	owner := d.Str("owner")
	target := notificationTarget(ctx, p, topic)
	users := slices.DeleteFunc(slices.Clone(target.users), func(u string) bool { return u == owner })
	base := notify.Notification{FromUser: owner, EmailContent: d.Str("reply"), DocumentType: refDT,
		DocumentName: topic.Str("reference_docname"), Link: target.link}
	n := base
	n.Subject, n.Type = target.subject, "Alert"
	if err := notify.NotifyAll(ctx, p, users, n); err != nil {
		return err
	}
	mentions := extractMentions(d.Str("reply"))
	if len(mentions) == 0 {
		return nil
	}
	sender := owner
	if u, ok := common.UserFields(ctx, p, []string{owner}, "name", "full_name")[owner]; ok && u.Str("full_name") != "" {
		sender = u.Str("full_name")
	}
	m := base
	m.Type = "Mention"
	m.Subject = fmt.Sprintf("<strong>%s</strong> mentioned you in a comment in <strong>%s</strong>", html.EscapeString(sender), html.EscapeString(target.title))
	if err := notify.NotifyAll(ctx, p, mentions, m); err != nil {
		return err
	}
	return mailMentions(ctx, p, mentions, sender, d.Str("reply"), target.link)
}

// mailMentions ports notify_mentions_via_email (only with a default outgoing Email Account).
func mailMentions(ctx context.Context, p *platform.Platform, mentions []string, sender, content, link string) error {
	if !common.OutgoingMailConfigured(ctx, p, nil) {
		return nil
	}
	var to []string
	for _, u := range common.UserFields(ctx, p, mentions, "name", "email", "enabled") {
		if u.Bool("enabled") && u.Str("email") != "" {
			to = append(to, u.Str("email"))
		}
	}
	subject := fmt.Sprintf("%s mentioned you in a comment", sender)
	body := fmt.Sprintf(`<p>%s mentioned you in a comment in your batch.</p><p><blockquote>%s</blockquote></p><div class="more-info"><a href="%s">Check Discussion</a></div>`,
		html.EscapeString(sender), content, html.EscapeString(link))
	for _, r := range to {
		if err := p.Mail.Send(ctx, platform.Mail{To: []string{r}, Subject: subject, HTML: body}); err != nil {
			return err
		}
	}
	return nil
}
