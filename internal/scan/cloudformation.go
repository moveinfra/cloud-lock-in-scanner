package scan

import (
	"regexp"
	"strings"

	"github.com/moveinfra/cloud-lock-in-scanner/internal/rules"
)

// cfnType matches `Type: AWS::X::Y` in YAML (quoted or not) and `"Type": "AWS::X::Y"` in JSON. Matching text
// instead of parsing YAML keeps short-form tags like !Ref, !GetAtt and !Sub from getting in the way.
var cfnType = regexp.MustCompile(`["']?\bType["']?[ \t]*:[ \t]*["']?(AWS::[A-Za-z0-9]+::[A-Za-z0-9]+(?:::[A-Za-z0-9]+)?)`)

// cfnParameterType matches AWS-specific parameter types, such as AWS::EC2::Image::Id and AWS::SSM::Parameter::Value<...>.
var cfnParameterType = regexp.MustCompile(`::(Id|Name|KeyName|GroupName|Value)$`)

func cloudFormation(src string, lines lineIndex) []Hit {
	if !strings.Contains(src, "AWS::") {
		return nil
	}
	var hits []Hit
	for _, m := range cfnType.FindAllStringSubmatchIndex(src, -1) {
		typ := src[m[2]:m[3]]
		if cfnParameterType.MatchString(typ) {
			continue // the type of a template parameter, not a resource
		}
		source := "cloudformation"
		if strings.HasPrefix(typ, "AWS::Serverless::") {
			source = "sam"
		}
		hits = append(hits, Hit{
			Cloud: "aws", Kind: rules.KindCloudFormation, Name: typ, Source: source, Text: typ,
			Line: lines.line(m[2]),
		})
	}
	return hits
}

var (
	slsProviderShort = regexp.MustCompile(`(?m)^provider:[ \t]*["']?([A-Za-z]+)`)
	slsProviderBlock = regexp.MustCompile(`(?m)^provider:[ \t]*(?:#.*)?\r?\n((?:(?:[ \t]+.*|#.*|\r?)\n)*(?:[ \t]+.*)?)`)
	slsNameKey       = regexp.MustCompile(`^name:[ \t]*["']?([A-Za-z]+)`)
	slsFunctions     = regexp.MustCompile(`(?m)^functions:`)
	slsEvent         = regexp.MustCompile(`(?m)^[ \t]*-[ \t]*(httpApi|http|websocket|sqs|sns|stream|s3|schedule|eventBridge|cloudwatchEvent|cloudwatchLog|cognitoUserPool|alb|iot|msk|activemq|rabbitmq|kinesis)[ \t]*:`)
)

// slsEvents maps a Serverless Framework event type to the AWS SDK service name it relies on.
var slsEvents = map[string]string{
	"http": "apigateway", "httpApi": "apigatewayv2", "websocket": "apigatewayv2",
	"sqs": "sqs", "sns": "sns", "s3": "s3", "kinesis": "kinesis",
	"schedule": "eventbridge", "eventBridge": "eventbridge", "cloudwatchEvent": "eventbridge",
	"cloudwatchLog": "logs", "cognitoUserPool": "cognitoidp", "alb": "elasticloadbalancingv2",
	"iot": "iot", "msk": "kafka", "activemq": "mq", "rabbitmq": "mq",
}

// slsFunctionsByProvider maps a Serverless Framework provider to the cloud and SDK name of its functions service.
var slsFunctionsByProvider = map[string][2]string{
	"aws":    {"aws", "lambda"},
	"google": {"gcp", "functions"},
	"azure":  {"azure", "functions"},
}

// slsProvider returns provider.name. Only keys directly under provider count: iam.role.name is not the provider.
func slsProvider(src string) string {
	if m := slsProviderBlock.FindStringSubmatch(src); m != nil {
		indent := -1
		for _, line := range strings.Split(m[1], "\n") {
			key := strings.TrimLeft(line, " \t")
			if strings.TrimSpace(key) == "" || key[0] == '#' {
				continue
			}
			if indent < 0 {
				indent = len(line) - len(key)
			}
			if n := slsNameKey.FindStringSubmatch(key); n != nil && len(line)-len(key) == indent {
				return strings.ToLower(n[1])
			}
		}
	} else if m := slsProviderShort.FindStringSubmatch(src); m != nil {
		return strings.ToLower(m[1])
	}
	return "aws"
}

// listItem returns the rest of the YAML list item whose "-" is indented by indent; rest starts inside its first line.
func listItem(rest string, indent int) string {
	for i := 0; i < len(rest); i++ {
		if rest[i] != '\n' {
			continue
		}
		line, _, _ := strings.Cut(rest[i+1:], "\n")
		key := strings.TrimLeft(line, " \t")
		if strings.TrimSpace(key) != "" && len(line)-len(key) <= indent {
			return rest[:i]
		}
	}
	return rest
}

func serverless(src string, lines lineIndex) []Hit {
	provider := slsProvider(src)
	fn, ok := slsFunctionsByProvider[provider]
	if !ok {
		return nil
	}
	var hits []Hit
	if m := slsFunctions.FindStringIndex(src); m != nil {
		hits = append(hits, Hit{
			Cloud: fn[0], Kind: rules.KindSDK, Name: fn[1], Source: "serverless functions",
			Text: "functions", Line: lines.line(m[0]),
		})
	}
	if provider != "aws" {
		return hits
	}
	for _, m := range slsEvent.FindAllStringSubmatchIndex(src, -1) {
		ev := src[m[2]:m[3]]
		name := slsEvents[ev]
		if ev == "stream" {
			// A stream event is DynamoDB unless the ARN or type on the next lines says Kinesis.
			name = "dynamodbstreams"
			next := listItem(src[m[1]:], strings.Index(src[m[0]:m[1]], "-"))
			if strings.Contains(strings.ToLower(next), "kinesis") {
				name = "kinesis"
			}
		}
		hits = append(hits, Hit{
			Cloud: "aws", Kind: rules.KindSDK, Name: name, Source: "serverless event", Text: ev,
			Line: lines.line(m[2]),
		})
	}
	return hits
}
