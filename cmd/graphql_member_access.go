package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	mauriceAccessListQuery      = `query($instance: String!) { mauriceAccessList(instance: $instance) }`
	recordMauriceAccessMutation = `mutation($instance: String!, $emails: [String!]!) {
	recordMauriceAccess(instance: $instance, emails: $emails)
}`
)

// MauriceAccessList calls the mauriceAccessList admin query: instance's
// member login emails, lower-cased and sorted.
func (c *GraphQLClient) MauriceAccessList(ctx context.Context, instance string) ([]string, error) {
	resp, err := c.execute(ctx, mauriceAccessListQuery, map[string]any{"instance": instance})
	if err != nil {
		return nil, err
	}
	var data struct {
		MauriceAccessList *[]string `json:"mauriceAccessList"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	if data.MauriceAccessList == nil {
		return nil, errors.New("parse mauriceAccessList: missing from the response")
	}
	return *data.MauriceAccessList, nil
}

// RecordMauriceAccess calls the recordMauriceAccess admin mutation, which
// records emails as the set Cloudflare Access was applied with on instance,
// and returns the apply time.
func (c *GraphQLClient) RecordMauriceAccess(ctx context.Context, instance string, emails []string) (time.Time, error) {
	resp, err := c.execute(ctx, recordMauriceAccessMutation, map[string]any{"instance": instance, "emails": emails})
	if err != nil {
		return time.Time{}, err
	}
	var data struct {
		RecordMauriceAccess *time.Time `json:"recordMauriceAccess"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return time.Time{}, fmt.Errorf("parse response: %w", err)
	}
	if data.RecordMauriceAccess == nil {
		return time.Time{}, errors.New("parse recordMauriceAccess: missing from the response")
	}
	return *data.RecordMauriceAccess, nil
}
