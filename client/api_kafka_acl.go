package client

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

const (
	KafkaAclPath  = "/api/v1/instances/%s/acls"
	DeleteAclPath = "/api/v1/instances/%s/acls/batch:delete"
)

func (c *Client) CreateKafkaAcls(ctx context.Context, instanceId string, param KafkaAclBindingParams) (*KafkaAclBindingVO, error) {
	if len(param.Params) == 0 {
		return nil, fmt.Errorf("missing ACL binding")
	}
	body, err := c.Post(ctx, fmt.Sprintf(KafkaAclPath, instanceId), param)
	if err != nil {
		return nil, err
	}
	acl := PageNumResultKafkaAclBindingVO{}
	err = json.Unmarshal(body, &acl)
	if err != nil {
		return nil, err
	}
	target := param.Params[0]
	for i := range acl.List {
		if kafkaAclMatches(acl.List[i], target) {
			return &acl.List[i], nil
		}
	}
	return c.waitKafkaAcl(ctx, instanceId, target, true)
}

func (c *Client) DeleteKafkaAcls(ctx context.Context, instanceId string, param KafkaAclBindingParams) error {
	_, err := c.Post(ctx, fmt.Sprintf(DeleteAclPath, instanceId), param)
	if err != nil {
		return err
	}
	for _, target := range param.Params {
		if _, err := c.waitKafkaAcl(ctx, instanceId, target, false); err != nil {
			return err
		}
	}
	return nil
}

// Require consecutive observations because a stale read can still show a deleted binding.
func (c *Client) waitKafkaAcl(ctx context.Context, instance string, target KafkaAclBindingParam, present bool) (*KafkaAclBindingVO, error) {
	const attempts = 10
	stable := 0
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(min(125*time.Millisecond<<i, 2*time.Second)):
			}
		}
		acl, err := c.lookupKafkaAcl(ctx, instance, target)
		if err != nil {
			return nil, fmt.Errorf("confirm ACL on %s: %w", instance, err)
		}
		if (acl != nil) == present {
			stable++
			if stable == 2 {
				return acl, nil
			}
		} else {
			stable = 0
		}
	}
	state := "absent after delete"
	if present {
		state = "present after create returned no matching binding"
	}
	identity, _ := FormatKafkaAclImportIdentity(target)
	return nil, fmt.Errorf("could not confirm ACL %q on %s was %s after %d reads", identity, instance, state, attempts)
}

func (c *Client) GetKafkaAcl(ctx context.Context, instanceId string, target KafkaAclBindingParam) (*KafkaAclBindingVO, error) {
	acl, err := c.lookupKafkaAcl(ctx, instanceId, target)
	if acl == nil && err == nil {
		return nil, &ErrorResponse{Code: 404, ErrorMessage: "acl not found"}
	}
	return acl, err
}

func (c *Client) lookupKafkaAcl(ctx context.Context, instanceId string, target KafkaAclBindingParam) (*KafkaAclBindingVO, error) {
	const pageSize = 100
	matches := make([]KafkaAclBindingVO, 0, 1)
	queryParams := map[string]string{
		"exactUser":         target.AccessControlParam.User,
		"resourceTypes":     target.ResourcePatternParam.ResourceType,
		"permissionType":    target.AccessControlParam.PermissionType,
		"fuzzyResourceName": target.ResourcePatternParam.Name,
		"size":              strconv.Itoa(pageSize),
	}
	for pageNumber := 1; ; pageNumber++ {
		queryParams["page"] = strconv.Itoa(pageNumber)
		body, err := c.Get(ctx, fmt.Sprintf(KafkaAclPath, instanceId), queryParams)
		if err != nil {
			return nil, err
		}
		var page PageNumResultKafkaAclBindingVO
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, err
		}
		for i := range page.List {
			if kafkaAclMatches(page.List[i], target) {
				matches = append(matches, page.List[i])
			}
		}
		if page.TotalPage != nil {
			if int64(pageNumber) >= *page.TotalPage {
				break
			}
			continue
		}
		if len(page.List) < pageSize {
			break
		}
	}
	switch len(matches) {
	case 0:
		return nil, nil
	case 1:
		return &matches[0], nil
	default:
		return nil, fmt.Errorf("multiple ACLs matched the requested identity")
	}
}

func kafkaAclMatches(candidate KafkaAclBindingVO, target KafkaAclBindingParam) bool {
	if candidate.AccessControl == nil || candidate.ResourcePattern == nil {
		return false
	}
	host := candidate.AccessControl.Host
	if host != nil && *host != "" && *host != "*" {
		return false
	}
	return candidate.AccessControl.User == target.AccessControlParam.User &&
		candidate.AccessControl.PermissionType == target.AccessControlParam.PermissionType &&
		candidate.AccessControl.OperationGroup.Name == target.AccessControlParam.OperationGroup &&
		candidate.ResourcePattern.ResourceType == target.ResourcePatternParam.ResourceType &&
		candidate.ResourcePattern.Name == target.ResourcePatternParam.Name &&
		candidate.ResourcePattern.PatternType == target.ResourcePatternParam.PatternType
}
