//go:build integration

package repositories

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"isnan.eu/meal-planner/functions/api/internal/core/domain"
	"isnan.eu/meal-planner/functions/api/internal/core/domain/roles"
	"isnan.eu/meal-planner/functions/api/internal/helper"
)

// Weeks used by the schedule tests. They are deliberately far in the future: their
// ExpiresAt (week start + 14 days) must never be in the past, or a TTL sweep could
// remove rows mid-test and make the suite time-dependent.
const (
	testYear  = 2030
	testWeek  = 10
	otherWeek = 11
)

// --- fixtures ----------------------------------------------------------------------

func newGroup(t *testing.T, d *dynamo, name string) *domain.Group {
	t.Helper()
	g := &domain.Group{Id: helper.NewId(), Name: name, CreatedAt: now()}
	if err := d.SaveGroup(g); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	return g
}

func newMember(t *testing.T, d *dynamo, g *domain.Group, name string, role roles.GROUP_ROLE) *domain.Member {
	t.Helper()
	m := &domain.Member{Id: helper.NewId(), Name: name, Role: role, GroupId: g.Id, GroupName: g.Name, CreatedAt: now()}
	if err := d.SaveMember(m); err != nil {
		t.Fatalf("SaveMember: %v", err)
	}
	return m
}

// joinGroup adds an existing member identity to another group, as an invite redeem does.
func joinGroup(t *testing.T, d *dynamo, g *domain.Group, m *domain.Member) *domain.Member {
	t.Helper()
	other := &domain.Member{Id: m.Id, Name: m.Name, Role: roles.Member, GroupId: g.Id, GroupName: g.Name, CreatedAt: now()}
	if err := d.SaveMember(other); err != nil {
		t.Fatalf("SaveMember: %v", err)
	}
	return other
}

func saveDefault(t *testing.T, d *dynamo, g *domain.Group, m *domain.Member, ws domain.WeeklySchedule) {
	t.Helper()
	s := &domain.MemberDefaultSchedule{ScheduleBase: domain.ScheduleBase{CreatedAt: now()}, WeeklySchedule: ws}
	if err := d.SaveMemberDefaultSchedule(g, m, s); err != nil {
		t.Fatalf("SaveMemberDefaultSchedule: %v", err)
	}
}

func saveWeek(t *testing.T, d *dynamo, g *domain.Group, m *domain.Member, week int, ws domain.WeeklySchedule) {
	t.Helper()
	s := &domain.MemberSchedule{Year: testYear, WeekNumber: week, ScheduleBase: domain.ScheduleBase{CreatedAt: now()}, WeeklySchedule: ws}
	if err := d.SaveMemberSchedule(g, m, s); err != nil {
		t.Fatalf("SaveMemberSchedule: %v", err)
	}
}

func saveComments(t *testing.T, d *dynamo, g *domain.Group, m *domain.Member, week int, monday domain.Comments) {
	t.Helper()
	c := &domain.MemberComments{
		Year: testYear, WeekNumber: week,
		ScheduleBase:   domain.ScheduleBase{CreatedAt: now()},
		WeeklyComments: domain.WeeklyComments{Monday: monday},
	}
	if err := d.SaveMemberComments(g, m, c); err != nil {
		t.Fatalf("SaveMemberComments: %v", err)
	}
}

func saveNotice(t *testing.T, d *dynamo, g *domain.Group, m *domain.Member, week int, content string, createdAt time.Time) {
	t.Helper()
	n := &domain.Notice{Year: testYear, WeekNumber: week, ScheduleBase: domain.ScheduleBase{CreatedAt: &createdAt}, Content: content}
	if err := d.SaveNotice(g, m, n); err != nil {
		t.Fatalf("SaveNotice: %v", err)
	}
}

// --- raw table probes (bypass the adapter so assertions don't trust what they test) -

func rawDB() *dynamodb.Client { return dynamodb.NewFromConfig(emuCfg) }

// partitionSKs lists the sort keys stored under a partition key, sorted.
func partitionSKs(t *testing.T, pk string) []string {
	t.Helper()
	p := dynamodb.NewQueryPaginator(rawDB(), &dynamodb.QueryInput{
		TableName:                 aws.String(tableName),
		KeyConditionExpression:    aws.String("PK = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: pk}},
	})
	sks := []string{}
	for p.HasMorePages() {
		out, err := p.NextPage(context.Background())
		if err != nil {
			t.Fatalf("query partition %s: %v", pk, err)
		}
		for _, it := range out.Items {
			sks = append(sks, it["SK"].(*types.AttributeValueMemberS).Value)
		}
	}
	sort.Strings(sks)
	return sks
}

// groupIndexCount counts the items GSI1 holds for a group (everything except the
// Group record itself, which has no GSI1 keys).
func groupIndexCount(t *testing.T, groupId string) int {
	t.Helper()
	p := dynamodb.NewQueryPaginator(rawDB(), &dynamodb.QueryInput{
		TableName:                 aws.String(tableName),
		IndexName:                 aws.String("GSI1"),
		KeyConditionExpression:    aws.String("GSI1PK = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: "group#" + groupId}},
	})
	n := 0
	for p.HasMorePages() {
		out, err := p.NextPage(context.Background())
		if err != nil {
			t.Fatalf("query GSI1 for group %s: %v", groupId, err)
		}
		n += len(out.Items)
	}
	return n
}

// --- groups ------------------------------------------------------------------------

func TestGroupRoundTripAndRename(t *testing.T) {
	d := NewDynamoDB()
	g := newGroup(t, d, "Family")

	got, err := d.GetGroup(g.Id)
	if err != nil || got == nil {
		t.Fatalf("GetGroup: got %v, err %v", got, err)
	}
	if got.Id != g.Id || got.Name != "Family" || !got.CreatedAt.Equal(*g.CreatedAt) {
		t.Errorf("GetGroup = %+v, want %+v", got, g)
	}

	if err := d.UpdateGroupName(g.Id, "Weekend house"); err != nil {
		t.Fatalf("UpdateGroupName: %v", err)
	}
	got, _ = d.GetGroup(g.Id)
	if got.Name != "Weekend house" {
		t.Errorf("name after rename = %q, want %q", got.Name, "Weekend house")
	}
}

// An unknown id is "not found" (nil, nil), which handlers turn into a 404 — not an error.
func TestGetGroupUnknownIsNilWithoutError(t *testing.T) {
	got, err := NewDynamoDB().GetGroup(helper.NewId())
	if err != nil || got != nil {
		t.Fatalf("GetGroup(unknown) = %v, %v; want nil, nil", got, err)
	}
}

// --- members -----------------------------------------------------------------------

// ListGroupMembers runs on GSI1 with a member# prefix: it must return only this
// group's members, and never the group's invites or schedules that share GSI1PK.
func TestListGroupMembersIsScopedToGroupAndEntity(t *testing.T) {
	d := NewDynamoDB()
	g := newGroup(t, d, "Family")
	other := newGroup(t, d, "Neighbours")
	alice := newMember(t, d, g, "Alice", roles.GroupAdmin)
	bob := newMember(t, d, g, "Bob", roles.Member)
	newMember(t, d, other, "Carol", roles.GroupAdmin)
	saveDefault(t, d, g, alice, domain.SystemDefaultWeeklySchedule)
	if err := d.SaveInvite(&domain.Invite{Code: helper.NewInviteCode(), GroupId: g.Id, GroupName: g.Name, CreatedBy: alice.Id, CreatedAt: now()}); err != nil {
		t.Fatalf("SaveInvite: %v", err)
	}

	members, err := d.ListGroupMembers(g.Id)
	if err != nil {
		t.Fatalf("ListGroupMembers: %v", err)
	}
	got := map[string]roles.GROUP_ROLE{}
	for _, m := range members {
		got[m.Name] = m.Role
	}
	want := map[string]roles.GROUP_ROLE{"Alice": roles.GroupAdmin, "Bob": roles.Member}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("members = %v, want %v", got, want)
	}

	m, err := d.GetMember(g.Id, bob.Id)
	if err != nil || m == nil || m.Name != "Bob" || m.Role != roles.Member || m.GroupName != "Family" {
		t.Errorf("GetMember = %+v, %v", m, err)
	}
	if m, err := d.GetMember(other.Id, bob.Id); err != nil || m != nil {
		t.Errorf("GetMember in a group Bob is not part of = %+v, %v; want nil, nil", m, err)
	}
}

// Redeem relies on the conditional write: a second redeem (or a race) must report
// "already a member" and leave the stored record untouched — in particular it must
// never downgrade the admin to a plain member.
func TestCreateMemberIfNotExistsNeverOverwrites(t *testing.T) {
	d := NewDynamoDB()
	g := newGroup(t, d, "Family")
	admin := &domain.Member{Id: helper.NewId(), Name: "Alice", Role: roles.GroupAdmin, GroupId: g.Id, GroupName: g.Name, CreatedAt: now()}

	created, err := d.CreateMemberIfNotExists(admin)
	if err != nil || !created {
		t.Fatalf("first CreateMemberIfNotExists = %v, %v; want true, nil", created, err)
	}

	downgrade := *admin
	downgrade.Role = roles.Member
	downgrade.Name = "Alice (via invite)"
	created, err = d.CreateMemberIfNotExists(&downgrade)
	if err != nil || created {
		t.Fatalf("second CreateMemberIfNotExists = %v, %v; want false, nil", created, err)
	}

	stored, _ := d.GetMember(g.Id, admin.Id)
	if stored.Role != roles.GroupAdmin || stored.Name != "Alice" {
		t.Errorf("stored member = %+v; the conditional write must not overwrite it", stored)
	}
}

// --- invites -----------------------------------------------------------------------

func TestInviteLifecycle(t *testing.T) {
	d := NewDynamoDB()
	g := newGroup(t, d, "Family")
	admin := newMember(t, d, g, "Alice", roles.GroupAdmin)
	expires := now().Add(7 * 24 * time.Hour)
	inv := &domain.Invite{Code: helper.NewInviteCode(), GroupId: g.Id, GroupName: g.Name, CreatedBy: admin.Id, CreatedAt: now(), ExpiresAt: &expires}
	if err := d.SaveInvite(inv); err != nil {
		t.Fatalf("SaveInvite: %v", err)
	}

	got, err := d.GetInvite(inv.Code)
	if err != nil || got == nil {
		t.Fatalf("GetInvite = %v, %v", got, err)
	}
	if got.GroupId != g.Id || got.GroupName != "Family" || got.CreatedBy != admin.Id || !got.ExpiresAt.Equal(expires) {
		t.Errorf("GetInvite = %+v, want %+v", got, inv)
	}

	// The invite list shares GSI1PK with the members: the invite# prefix must keep
	// the member record out of it.
	list, err := d.ListGroupInvites(g.Id)
	if err != nil || len(list) != 1 || list[0].Code != inv.Code {
		t.Fatalf("ListGroupInvites = %+v, %v; want exactly the one invite", list, err)
	}

	if err := d.DeleteInvite(inv.Code); err != nil {
		t.Fatalf("DeleteInvite: %v", err)
	}
	if got, err := d.GetInvite(inv.Code); err != nil || got != nil {
		t.Errorf("GetInvite after delete = %+v, %v; want nil, nil", got, err)
	}
	if list, _ := d.ListGroupInvites(g.Id); len(list) != 0 {
		t.Errorf("ListGroupInvites after delete = %+v; want empty", list)
	}
}

// --- schedules, comments, notices --------------------------------------------------

// GetMemberData drives the schedule screen: across all of the member's groups it must
// return every member's default plus only the requested week's schedules, comments
// and notices, with notices newest first.
func TestGetMemberDataSelectsRequestedWeek(t *testing.T) {
	d := NewDynamoDB()
	g := newGroup(t, d, "Family")
	alice := newMember(t, d, g, "Alice", roles.GroupAdmin)
	bob := newMember(t, d, g, "Bob", roles.Member)

	saveDefault(t, d, g, alice, domain.SystemDefaultWeeklySchedule)
	saveDefault(t, d, g, bob, domain.SystemDefaultGuestWeeklySchedule)
	saveWeek(t, d, g, alice, testWeek, domain.WeeklySchedule{Monday: 1, Tuesday: 2})
	saveWeek(t, d, g, alice, otherWeek, domain.WeeklySchedule{Monday: 3})
	saveComments(t, d, g, alice, testWeek, domain.Comments{Lunch: "back late"})
	saveComments(t, d, g, alice, otherWeek, domain.Comments{Dinner: "not this week"})
	older := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	saveNotice(t, d, g, alice, testWeek, "older notice", older)
	saveNotice(t, d, g, bob, testWeek, "newer notice", older.Add(30*time.Minute))
	saveNotice(t, d, g, bob, otherWeek, "other week", older)

	defaults, weeks, comments, notices, err := d.GetMemberData(alice.Id, testYear, testWeek)
	if err != nil {
		t.Fatalf("GetMemberData: %v", err)
	}

	gotDefaults := map[string]domain.WeeklySchedule{}
	for _, s := range defaults {
		gotDefaults[s.MemberName] = s.WeeklySchedule
	}
	if gotDefaults["Alice"] != domain.SystemDefaultWeeklySchedule || gotDefaults["Bob"] != domain.SystemDefaultGuestWeeklySchedule || len(gotDefaults) != 2 {
		t.Errorf("defaults = %+v; want Alice=all meals, Bob=none", gotDefaults)
	}

	if len(weeks) != 1 || weeks[0].WeekNumber != testWeek || weeks[0].WeeklySchedule != (domain.WeeklySchedule{Monday: 1, Tuesday: 2}) {
		t.Errorf("week schedules = %+v; want only Alice's week %d", weeks, testWeek)
	}

	if len(comments) != 1 || comments[0].Monday.Lunch != "back late" {
		t.Errorf("comments = %+v; want only week %d's", comments, testWeek)
	}

	contents := []string{}
	for _, n := range notices {
		contents = append(contents, n.Content)
	}
	if strings.Join(contents, ",") != "newer notice,older notice" {
		t.Errorf("notices = %v; want week %d's, newest first", contents, testWeek)
	}
}

func TestDeleteNoticeRemovesOnlyThatWeek(t *testing.T) {
	d := NewDynamoDB()
	g := newGroup(t, d, "Family")
	alice := newMember(t, d, g, "Alice", roles.GroupAdmin)
	saveNotice(t, d, g, alice, testWeek, "this week", time.Now().UTC())
	saveNotice(t, d, g, alice, otherWeek, "next week", time.Now().UTC())

	if err := d.DeleteNotice(g, alice, testYear, testWeek); err != nil {
		t.Fatalf("DeleteNotice: %v", err)
	}

	if _, _, _, n, _ := d.GetMemberData(alice.Id, testYear, testWeek); len(n) != 0 {
		t.Errorf("week %d notices after delete = %d; want 0", testWeek, len(n))
	}
	if _, _, _, n, _ := d.GetMemberData(alice.Id, testYear, otherWeek); len(n) != 1 {
		t.Errorf("week %d notices after deleting week %d = %d; want 1", otherWeek, testWeek, len(n))
	}
}

// --- removal -----------------------------------------------------------------------

// Leaving (or being kicked from) one group must delete every row the member has in
// that group and nothing from their other groups. The SK filtering happens in code
// because DynamoDB rejects sort-key attributes in a FilterExpression.
func TestDeleteMemberGroupDataKeepsOtherGroups(t *testing.T) {
	d := NewDynamoDB()
	family := newGroup(t, d, "Family")
	work := newGroup(t, d, "Work")
	alice := newMember(t, d, family, "Alice", roles.Member)
	aliceAtWork := joinGroup(t, d, work, alice)

	for _, g := range []*domain.Group{family, work} {
		m := alice
		if g == work {
			m = aliceAtWork
		}
		saveDefault(t, d, g, m, domain.SystemDefaultWeeklySchedule)
		saveWeek(t, d, g, m, testWeek, domain.WeeklySchedule{Monday: 1})
		saveComments(t, d, g, m, testWeek, domain.Comments{Lunch: "hi"})
		saveNotice(t, d, g, m, testWeek, "notice", time.Now().UTC())
	}

	if err := d.DeleteMemberGroupData(alice.Id, family.Id); err != nil {
		t.Fatalf("DeleteMemberGroupData: %v", err)
	}

	for _, sk := range partitionSKs(t, "member#"+alice.Id) {
		if strings.Contains(sk, "group#"+family.Id) {
			t.Errorf("row %q of the left group survived", sk)
		}
	}
	want := []string{
		fmt.Sprintf("comments#%d-%d#group#%s", testYear, testWeek, work.Id),
		"group#" + work.Id,
		fmt.Sprintf("notice#%d-%d#group#%s", testYear, testWeek, work.Id),
		fmt.Sprintf("schedule#%d-%d#group#%s", testYear, testWeek, work.Id),
		"schedule#default#group#" + work.Id,
	}
	sort.Strings(want)
	if got := partitionSKs(t, "member#"+alice.Id); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("remaining rows =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Deleting a group removes the group record plus everything under its GSI1PK. The
// group is seeded with more than 25 rows so the BatchWriteItem chunking (25 per call)
// is exercised, and a sibling group checks the cascade does not over-reach.
func TestDeleteGroupCascadeRemovesEverythingAcrossBatches(t *testing.T) {
	d := NewDynamoDB()
	g := newGroup(t, d, "Big family")
	sibling := newGroup(t, d, "Sibling")
	siblingAdmin := newMember(t, d, sibling, "Zoe", roles.GroupAdmin)
	saveDefault(t, d, sibling, siblingAdmin, domain.SystemDefaultWeeklySchedule)

	admin := newMember(t, d, g, "Admin", roles.GroupAdmin)
	if err := d.SaveInvite(&domain.Invite{Code: helper.NewInviteCode(), GroupId: g.Id, GroupName: g.Name, CreatedBy: admin.Id, CreatedAt: now()}); err != nil {
		t.Fatalf("SaveInvite: %v", err)
	}
	for i := 0; i < 8; i++ { // 8 members x 4 rows + admin + invite = 34 GSI1 rows
		m := newMember(t, d, g, fmt.Sprintf("Member %d", i), roles.Member)
		saveDefault(t, d, g, m, domain.SystemDefaultWeeklySchedule)
		saveWeek(t, d, g, m, testWeek, domain.WeeklySchedule{Friday: 2})
		saveComments(t, d, g, m, testWeek, domain.Comments{Dinner: "pizza"})
	}
	if n := groupIndexCount(t, g.Id); n <= 25 {
		t.Fatalf("seeded %d GSI1 rows; need more than 25 to cross a batch boundary", n)
	}

	if err := d.DeleteGroupCascade(g.Id); err != nil {
		t.Fatalf("DeleteGroupCascade: %v", err)
	}

	if got, _ := d.GetGroup(g.Id); got != nil {
		t.Errorf("group record survived the cascade: %+v", got)
	}
	if n := groupIndexCount(t, g.Id); n != 0 {
		t.Errorf("%d GSI1 rows survived the cascade", n)
	}
	if got, _ := d.GetGroup(sibling.Id); got == nil {
		t.Error("sibling group was deleted")
	}
	if n := groupIndexCount(t, sibling.Id); n != 2 {
		t.Errorf("sibling group has %d GSI1 rows; want 2 untouched", n)
	}
}
