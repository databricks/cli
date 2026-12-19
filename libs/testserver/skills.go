package testserver

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	sdktime "github.com/databricks/databricks-sdk-go/common/types/time"
	"github.com/databricks/databricks-sdk-go/service/catalog"
	"go.yaml.in/yaml/v4"
)

// SkillsCreate fakes POST /api/2.1/unity-catalog/skills.
//
// `parent` (schemas/{catalog}.{schema}) and `skill_id` arrive as query
// parameters and the Skill is wrapped in "skill". The server derives the
// resource name skills/{catalog}.{schema}.{skill}, stored in lowercase. As on
// a real workspace, the bundle root /Skills/{catalog}/{schema}/{skill} isn't
// a directory the Files API reports until something creates it, so a HEAD on
// it is a 404 right after the create. The map is keyed by the
// {catalog}.{schema}.{skill} portion, the path segment of the later get,
// finalize and delete.
func (s *FakeWorkspace) SkillsCreate(req Request) Response {
	defer s.LockUnlock()()

	var request struct {
		Skill catalog.Skill `json:"skill"`
	}
	if err := json.Unmarshal(req.Body, &request); err != nil {
		return Response{
			Body:       fmt.Sprintf("internal error: %s", err),
			StatusCode: http.StatusInternalServerError,
		}
	}

	schema := strings.TrimPrefix(req.URL.Query().Get("parent"), "schemas/")
	key := strings.ToLower(schema + "." + req.URL.Query().Get("skill_id"))
	if _, exists := s.Skills[key]; exists {
		return Response{
			StatusCode: http.StatusConflict,
			Body: map[string]string{
				"error_code": "ALREADY_EXISTS",
				"message":    fmt.Sprintf("Skill '%s' already exists", key),
			},
		}
	}

	now := sdktime.New(time.Unix(0, nowNano()).UTC())
	skill := catalog.Skill{
		Name:           "skills/" + key,
		Comment:        request.Skill.Comment,
		CreatedBy:      s.CurrentUser().UserName,
		UpdatedBy:      s.CurrentUser().UserName,
		EffectiveOwner: s.CurrentUser().UserName,
		MetastoreId:    TestMetastore.MetastoreId,
		CreateTime:     now,
		UpdateTime:     now,
	}
	skill.Etag = skillEtag(skill)
	s.Skills[key] = skill
	return Response{
		Body: skill,
	}
}

// SkillsFinalize fakes POST /api/2.1/unity-catalog/skills/{name}/finalize. It
// reads SKILL.md at the bundle root and sets bundle_name and description from
// its YAML frontmatter; a failed validation changes nothing.
func (s *FakeWorkspace) SkillsFinalize(key string) Response {
	defer s.LockUnlock()()

	skill, ok := s.Skills[key]
	if !ok {
		return skillNotFound(key)
	}

	manifest := skillRootPath(key) + "/SKILL.md"
	entry, ok := s.files[manifest]
	if !ok {
		return skillInvalid(manifest + " does not exist")
	}
	name, description, err := parseSkillFrontmatter(entry.Data)
	if err != nil {
		return skillInvalid(fmt.Sprintf("%s: %s", manifest, err))
	}

	now := sdktime.New(time.Unix(0, nowNano()).UTC())
	skill.BundleName = name
	skill.Description = description
	skill.FinalizeTime = now
	skill.UpdateTime = now
	skill.UpdatedBy = s.CurrentUser().UserName
	skill.Etag = skillEtag(skill)
	s.Skills[key] = skill
	return Response{
		Body: skill,
	}
}

// SkillsGet fakes GET /api/2.1/unity-catalog/skills/{name}.
func (s *FakeWorkspace) SkillsGet(key string) Response {
	defer s.LockUnlock()()

	skill, ok := s.Skills[key]
	if !ok {
		return skillNotFound(key)
	}
	return Response{
		Body: skill,
	}
}

// SkillsDelete fakes DELETE /api/2.1/unity-catalog/skills/{name}. The bundle
// path stops being available with the skill; the real service deletes the
// managed data asynchronously.
func (s *FakeWorkspace) SkillsDelete(key string) Response {
	defer s.LockUnlock()()

	if _, ok := s.Skills[key]; !ok {
		return skillNotFound(key)
	}
	s.removePathsUnder(skillRootPath(key))
	delete(s.Skills, key)
	return Response{}
}

// skillKey is the key a skill is stored under: the {catalog}.{schema}.{skill}
// segment of its resource name, which the service stores in lowercase.
func skillKey(name string) string {
	return strings.ToLower(name)
}

// skillRootPath is the Files API path of the bundle of the skill stored under key.
func skillRootPath(key string) string {
	return "/Skills/" + strings.ReplaceAll(key, ".", "/")
}

func skillEtag(skill catalog.Skill) string {
	return base64.StdEncoding.EncodeToString([]byte(strconv.FormatInt(skill.UpdateTime.AsTime().UnixNano(), 10)))
}

func skillNotFound(key string) Response {
	return Response{
		StatusCode: http.StatusNotFound,
		Body: map[string]string{
			"error_code": "NOT_FOUND",
			"message":    fmt.Sprintf("Skill '%s' does not exist.", key),
		},
	}
}

func skillInvalid(message string) Response {
	return Response{
		StatusCode: http.StatusBadRequest,
		Body: map[string]string{
			"error_code": "INVALID_PARAMETER_VALUE",
			"message":    message,
		},
	}
}

// parseSkillFrontmatter returns the name and description of the YAML
// frontmatter that SKILL.md starts with, between two "---" lines.
func parseSkillFrontmatter(data []byte) (name, description string, err error) {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	rest, ok := bytes.CutPrefix(data, []byte("---\n"))
	if !ok {
		return "", "", errors.New("SKILL.md must start with YAML frontmatter")
	}
	front, _, ok := bytes.Cut(rest, []byte("\n---"))
	if !ok {
		return "", "", errors.New("SKILL.md frontmatter is not closed")
	}
	var fields struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if err := yaml.Unmarshal(front, &fields); err != nil {
		return "", "", fmt.Errorf("SKILL.md frontmatter is not valid YAML: %w", err)
	}
	if fields.Name == "" {
		return "", "", errors.New("SKILL.md frontmatter has no name")
	}
	if strings.TrimSpace(fields.Description) == "" {
		return "", "", errors.New("SKILL.md frontmatter has no description")
	}
	return fields.Name, fields.Description, nil
}
