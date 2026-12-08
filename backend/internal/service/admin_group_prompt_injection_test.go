package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type promptInjectionGroupRepoStub struct {
	GroupRepository
	created *Group
	updated *Group
	getByID *Group
}

func (s *promptInjectionGroupRepoStub) Create(_ context.Context, g *Group) error {
	s.created = g
	return nil
}

func (s *promptInjectionGroupRepoStub) GetByID(_ context.Context, _ int64) (*Group, error) {
	if s.getByID == nil {
		return nil, ErrGroupNotFound
	}
	copied := *s.getByID
	return &copied, nil
}

func (s *promptInjectionGroupRepoStub) Update(_ context.Context, g *Group) error {
	s.updated = g
	return nil
}

type promptInjectionAuthCacheInvalidatorStub struct {
	APIKeyAuthCacheInvalidator
	invalidatedGroupIDs []int64
}

func (s *promptInjectionAuthCacheInvalidatorStub) InvalidateAuthCacheByGroupID(_ context.Context, groupID int64) {
	s.invalidatedGroupIDs = append(s.invalidatedGroupIDs, groupID)
}

func TestIsValidPromptInjectionMode(t *testing.T) {
	require.True(t, IsValidPromptInjectionMode(PromptInjectionModeSystemPrepend))
	require.True(t, IsValidPromptInjectionMode(PromptInjectionModeSystemAppend))
	require.True(t, IsValidPromptInjectionMode(PromptInjectionModeUserPrepend))
	require.True(t, IsValidPromptInjectionMode(PromptInjectionModeUserAppend))

	require.False(t, IsValidPromptInjectionMode(""))
	require.False(t, IsValidPromptInjectionMode(" "))
	require.False(t, IsValidPromptInjectionMode("system_replace"))
	require.False(t, IsValidPromptInjectionMode("SYSTEM_PREPEND"))
}

func TestGroupActivePromptInjection(t *testing.T) {
	var nilGroup *Group
	mode, content, ok := nilGroup.ActivePromptInjection()
	require.False(t, ok)
	require.Empty(t, mode)
	require.Empty(t, content)

	disabled := &Group{
		PromptInjectionEnabled: false,
		PromptInjectionMode:    PromptInjectionModeSystemAppend,
		PromptInjectionContent: "hello",
	}
	_, _, ok = disabled.ActivePromptInjection()
	require.False(t, ok)

	blank := &Group{
		PromptInjectionEnabled: true,
		PromptInjectionMode:    PromptInjectionModeSystemAppend,
		PromptInjectionContent: " \n\t ",
	}
	_, _, ok = blank.ActivePromptInjection()
	require.False(t, ok)

	valid := &Group{
		PromptInjectionEnabled: true,
		PromptInjectionMode:    PromptInjectionModeUserAppend,
		PromptInjectionContent: "  keep leading spaces\n",
	}
	mode, content, ok = valid.ActivePromptInjection()
	require.True(t, ok)
	require.Equal(t, PromptInjectionModeUserAppend, mode)
	require.Equal(t, "  keep leading spaces\n", content)

	for _, fallbackMode := range []string{"", "unknown_mode"} {
		g := &Group{
			PromptInjectionEnabled: true,
			PromptInjectionMode:    fallbackMode,
			PromptInjectionContent: "fallback prompt",
		}
		mode, content, ok = g.ActivePromptInjection()
		require.True(t, ok)
		require.Equal(t, PromptInjectionModeSystemPrepend, mode)
		require.Equal(t, "fallback prompt", content)
	}
}

func TestAdminCreateGroupPromptInjectionValidation(t *testing.T) {
	t.Run("empty mode defaults to system_prepend", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{}
		svc := &adminServiceImpl{groupRepo: repo}

		created, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
			Name:           "default-mode",
			Platform:       PlatformAnthropic,
			RateMultiplier: 1,
		})
		require.NoError(t, err)
		require.False(t, created.PromptInjectionEnabled)
		require.Equal(t, PromptInjectionModeSystemPrepend, created.PromptInjectionMode)
		require.Empty(t, created.PromptInjectionContent)
	})

	t.Run("disabled with draft content allowed", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{}
		svc := &adminServiceImpl{groupRepo: repo}

		created, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
			Name:                   "draft-group",
			Platform:               PlatformOpenAI,
			RateMultiplier:         1,
			PromptInjectionEnabled: false,
			PromptInjectionMode:    PromptInjectionModeUserPrepend,
			PromptInjectionContent: "draft prompt",
		})
		require.NoError(t, err)
		require.False(t, created.PromptInjectionEnabled)
		require.Equal(t, PromptInjectionModeUserPrepend, created.PromptInjectionMode)
		require.Equal(t, "draft prompt", created.PromptInjectionContent)
	})

	t.Run("invalid non-empty mode rejected even when disabled", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{}
		svc := &adminServiceImpl{groupRepo: repo}

		_, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
			Name:                "bad-mode",
			Platform:            PlatformAnthropic,
			RateMultiplier:      1,
			PromptInjectionMode: "invalid_mode",
		})
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		require.Equal(t, "INVALID_PROMPT_INJECTION_MODE", infraerrors.Reason(err))
		require.Nil(t, repo.created)
	})

	t.Run("enabled with blank content rejected", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{}
		svc := &adminServiceImpl{groupRepo: repo}

		_, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
			Name:                   "blank-content",
			Platform:               PlatformGemini,
			RateMultiplier:         1,
			PromptInjectionEnabled: true,
			PromptInjectionContent: "   \n\t ",
		})
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		require.Equal(t, "PROMPT_INJECTION_CONTENT_REQUIRED", infraerrors.Reason(err))
		require.Nil(t, repo.created)
	})

	t.Run("utf8 byte boundary enforced at 65536 bytes", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{}
		svc := &adminServiceImpl{groupRepo: repo}

		exact := strings.Repeat("a", MaxPromptInjectionContentBytes)
		created, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
			Name:                   "exact-limit",
			Platform:               PlatformAnthropic,
			RateMultiplier:         1,
			PromptInjectionEnabled: true,
			PromptInjectionContent: exact,
		})
		require.NoError(t, err)
		require.Len(t, created.PromptInjectionContent, MaxPromptInjectionContentBytes)

		// 21846 Chinese characters = 65538 UTF-8 bytes (> 65536 bytes, even though rune count < 65536).
		tooLarge := strings.Repeat("中", 21846)
		_, err = svc.CreateGroup(context.Background(), &CreateGroupInput{
			Name:                   "over-limit",
			Platform:               PlatformAnthropic,
			RateMultiplier:         1,
			PromptInjectionEnabled: false,
			PromptInjectionContent: tooLarge,
		})
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		require.Equal(t, "PROMPT_INJECTION_CONTENT_TOO_LARGE", infraerrors.Reason(err))
	})

	t.Run("simple mode preserves prompt injection fields", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{}
		svc := &adminServiceImpl{cfg: &config.Config{RunMode: config.RunModeSimple}, groupRepo: repo}

		created, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
			Name:                   "simple-injected",
			Platform:               PlatformAnthropic,
			RateMultiplier:         5,
			PromptInjectionEnabled: true,
			PromptInjectionMode:    PromptInjectionModeSystemAppend,
			PromptInjectionContent: "simple prompt",
		})
		require.NoError(t, err)
		require.Equal(t, 1.0, created.RateMultiplier)
		require.True(t, created.PromptInjectionEnabled)
		require.Equal(t, PromptInjectionModeSystemAppend, created.PromptInjectionMode)
		require.Equal(t, "simple prompt", created.PromptInjectionContent)
	})
}

func TestAdminUpdateGroupPromptInjectionMergedValidation(t *testing.T) {
	truth := true
	falsy := false
	strPtr := func(v string) *string { return &v }

	t.Run("enabling without existing content rejected", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{
			getByID: &Group{
				ID:                     10,
				Name:                   "g",
				Platform:               PlatformAnthropic,
				Status:                 StatusActive,
				PromptInjectionEnabled: false,
				PromptInjectionMode:    PromptInjectionModeSystemPrepend,
				PromptInjectionContent: "",
			},
		}
		svc := &adminServiceImpl{groupRepo: repo}

		_, err := svc.UpdateGroup(context.Background(), 10, &UpdateGroupInput{
			PromptInjectionEnabled: &truth,
		})
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		require.Equal(t, "PROMPT_INJECTION_CONTENT_REQUIRED", infraerrors.Reason(err))
		require.Nil(t, repo.updated)
	})

	t.Run("clearing content while enabled rejected", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{
			getByID: &Group{
				ID:                     11,
				Name:                   "g",
				Platform:               PlatformOpenAI,
				Status:                 StatusActive,
				PromptInjectionEnabled: true,
				PromptInjectionMode:    PromptInjectionModeSystemAppend,
				PromptInjectionContent: "active prompt",
			},
		}
		svc := &adminServiceImpl{groupRepo: repo}

		_, err := svc.UpdateGroup(context.Background(), 11, &UpdateGroupInput{
			PromptInjectionContent: strPtr("   "),
		})
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		require.Equal(t, "PROMPT_INJECTION_CONTENT_REQUIRED", infraerrors.Reason(err))
		require.Nil(t, repo.updated)
	})

	t.Run("enabling with existing draft succeeds and invalidates auth cache", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{
			getByID: &Group{
				ID:                     12,
				Name:                   "g",
				Platform:               PlatformGrok,
				Status:                 StatusActive,
				PromptInjectionEnabled: false,
				PromptInjectionMode:    PromptInjectionModeUserAppend,
				PromptInjectionContent: "saved draft",
			},
		}
		invalidator := &promptInjectionAuthCacheInvalidatorStub{}
		svc := &adminServiceImpl{groupRepo: repo, authCacheInvalidator: invalidator}

		updated, err := svc.UpdateGroup(context.Background(), 12, &UpdateGroupInput{
			PromptInjectionEnabled: &truth,
		})
		require.NoError(t, err)
		require.True(t, updated.PromptInjectionEnabled)
		require.Equal(t, PromptInjectionModeUserAppend, updated.PromptInjectionMode)
		require.Equal(t, "saved draft", updated.PromptInjectionContent)
		require.Equal(t, []int64{12}, invalidator.invalidatedGroupIDs)
	})

	t.Run("disabling preserves existing content", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{
			getByID: &Group{
				ID:                     13,
				Name:                   "g",
				Platform:               PlatformComposite,
				Status:                 StatusActive,
				PromptInjectionEnabled: true,
				PromptInjectionMode:    PromptInjectionModeSystemPrepend,
				PromptInjectionContent: "keep draft",
			},
		}
		svc := &adminServiceImpl{groupRepo: repo}

		updated, err := svc.UpdateGroup(context.Background(), 13, &UpdateGroupInput{
			PromptInjectionEnabled: &falsy,
		})
		require.NoError(t, err)
		require.False(t, updated.PromptInjectionEnabled)
		require.Equal(t, "keep draft", updated.PromptInjectionContent)
	})

	t.Run("empty mode resets to system_prepend and invalid mode fails", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{
			getByID: &Group{
				ID:                     14,
				Name:                   "g",
				Platform:               PlatformAnthropic,
				Status:                 StatusActive,
				PromptInjectionEnabled: false,
				PromptInjectionMode:    PromptInjectionModeUserPrepend,
				PromptInjectionContent: "",
			},
		}
		svc := &adminServiceImpl{groupRepo: repo}

		updated, err := svc.UpdateGroup(context.Background(), 14, &UpdateGroupInput{
			PromptInjectionMode: strPtr(""),
		})
		require.NoError(t, err)
		require.Equal(t, PromptInjectionModeSystemPrepend, updated.PromptInjectionMode)

		_, err = svc.UpdateGroup(context.Background(), 14, &UpdateGroupInput{
			PromptInjectionMode: strPtr("bad"),
		})
		require.Error(t, err)
		require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
		require.Equal(t, "INVALID_PROMPT_INJECTION_MODE", infraerrors.Reason(err))
	})

	t.Run("unrelated update and platform switch preserve prompt injection", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{
			getByID: &Group{
				ID:                     15,
				Name:                   "g",
				Platform:               PlatformOpenAI,
				Status:                 StatusActive,
				PromptInjectionEnabled: true,
				PromptInjectionMode:    PromptInjectionModeSystemAppend,
				PromptInjectionContent: "cross-platform prompt",
			},
		}
		svc := &adminServiceImpl{groupRepo: repo}

		updated, err := svc.UpdateGroup(context.Background(), 15, &UpdateGroupInput{
			Platform:    PlatformAnthropic,
			Description: strPtr("updated desc"),
		})
		require.NoError(t, err)
		require.True(t, updated.PromptInjectionEnabled)
		require.Equal(t, PromptInjectionModeSystemAppend, updated.PromptInjectionMode)
		require.Equal(t, "cross-platform prompt", updated.PromptInjectionContent)
	})

	t.Run("simple mode update preserves prompt injection", func(t *testing.T) {
		repo := &promptInjectionGroupRepoStub{
			getByID: &Group{
				ID:                     16,
				Name:                   "g",
				Platform:               PlatformAnthropic,
				Status:                 StatusActive,
				PromptInjectionEnabled: false,
				PromptInjectionMode:    PromptInjectionModeSystemPrepend,
				PromptInjectionContent: "",
			},
		}
		svc := &adminServiceImpl{cfg: &config.Config{RunMode: config.RunModeSimple}, groupRepo: repo}

		updated, err := svc.UpdateGroup(context.Background(), 16, &UpdateGroupInput{
			PromptInjectionEnabled: &truth,
			PromptInjectionMode:    strPtr(PromptInjectionModeUserPrepend),
			PromptInjectionContent: strPtr("simple updated prompt"),
		})
		require.NoError(t, err)
		require.True(t, updated.PromptInjectionEnabled)
		require.Equal(t, PromptInjectionModeUserPrepend, updated.PromptInjectionMode)
		require.Equal(t, "simple updated prompt", updated.PromptInjectionContent)
	})
}
