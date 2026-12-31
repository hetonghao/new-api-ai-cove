package model

import (
	"math/rand/v2"
	"time"
)

func (s *codingPlanSchedule) pickWithinAutomaticPool(selected int, candidates []int, now time.Time) int {
	decisions := s.routingDecisions(candidates, now)
	var total int
	for _, id := range candidates {
		total += decisions[id].halfWeights
	}
	if decisions[selected].halfWeights == 0 || total == 0 {
		return selected
	}
	draw := rand.IntN(total)
	for _, id := range candidates {
		draw -= decisions[id].halfWeights
		if draw < 0 {
			return id
		}
	}
	return selected
}

func (s *codingPlanSchedule) pickZeroWeightAutomaticPool(channels []int, manualTotal int, now time.Time) int {
	if manualTotal <= 0 {
		return 0
	}
	var automatic []int
	for _, id := range channels {
		if s.quotas[id].decision(now).halfWeights == 0 {
			continue
		}
		if channelsIDM[id].GetWeight() > 0 {
			return 0
		}
		automatic = append(automatic, id)
	}
	const minimumAutomaticPoolWeight = 1
	if len(automatic) == 0 || rand.IntN(manualTotal+minimumAutomaticPoolWeight) >= minimumAutomaticPoolWeight {
		return 0
	}
	return s.pickWithinAutomaticPool(automatic[0], automatic, now)
}
