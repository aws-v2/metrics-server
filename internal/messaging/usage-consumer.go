package messaging

import (
	"fmt"
)

func RegisterUsageConsumers(
	consumer *UsageConsumer,
	prefix string,
) error {

	services := []string{
		"s3",
		"ec2",
		"rds",
		"lambda",
		"sagemaker",
	}

	for _, service := range services {

		subject := fmt.Sprintf(
			"%s.%s.metrics.usage",
			prefix,
			service,
		)

		durable := fmt.Sprintf(
			"billing-%s-usage",
			service,
		)

		if err := consumer.Subscribe(subject, durable); err != nil {
			return err
		}
	}

	return nil
}
