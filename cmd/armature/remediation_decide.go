package main

import (
	"time"

	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/promotion"
)

func remediationDecide(appCtx *config.Context, viewer string, now int64) func(string, promotion.Graph) error {
	if now == 0 {
		now = time.Now().Unix()
	}
	var owner func(string) error
	if appCtx != nil {
		owner = func(issue string) error {
			return requirePublishedOwner(appCtx, issue, viewer)
		}
	}
	return promotion.RemediationDecide(viewer, now, owner)
}

func planOptsForRemediation(appCtx *config.Context, viewer string) promotion.PlanOpts {
	now := time.Now().Unix()
	return promotion.PlanOpts{
		Viewer: viewer,
		Now:    now,
		Decide: remediationDecide(appCtx, viewer, now),
	}
}
