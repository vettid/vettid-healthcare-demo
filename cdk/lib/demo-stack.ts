import * as cdk from 'aws-cdk-lib';
import * as ec2 from 'aws-cdk-lib/aws-ec2';
import * as rds from 'aws-cdk-lib/aws-rds';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as ecs from 'aws-cdk-lib/aws-ecs';
import * as ecsPatterns from 'aws-cdk-lib/aws-ecs-patterns';
import * as ecr from 'aws-cdk-lib/aws-ecr';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as cloudfront from 'aws-cdk-lib/aws-cloudfront';
import * as origins from 'aws-cdk-lib/aws-cloudfront-origins';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as secretsmanager from 'aws-cdk-lib/aws-secretsmanager';
import { Construct } from 'constructs';

/**
 * VettID Healthcare Demo Stack
 *
 * Provisions all infrastructure for the demo:
 * - VPC with public/private subnets
 * - RDS PostgreSQL with IAM auth (for Scenarios A, B, C)
 * - orgAudit DynamoDB table (for org vault audit events)
 * - Demo Nitro EC2 instance (runs the org vault enclave, separate from production)
 * - ECS Fargate service (HealthCorp demo backend)
 * - S3 + CloudFront for the demo frontend at demo.vettid.dev/healthcare/
 */
export class DemoStack extends cdk.Stack {
  public readonly vpc: ec2.Vpc;
  public readonly rdsInstance: rds.DatabaseInstance;
  public readonly auditTable: dynamodb.Table;
  public readonly enclaveInstance: ec2.Instance;
  public readonly natsInstance: ec2.Instance;
  public readonly vsockSecret: secretsmanager.Secret;
  public readonly demoServiceNATSCreds: secretsmanager.Secret;
  public readonly demoService: ecsPatterns.ApplicationLoadBalancedFargateService;
  public readonly frontendBucket: s3.Bucket;
  public readonly distribution: cloudfront.Distribution;

  constructor(scope: Construct, id: string, props?: cdk.StackProps) {
    super(scope, id, props);

    // ========== VPC ==========
    // Dedicated VPC for the demo, isolated from production VettID infrastructure
    this.vpc = new ec2.Vpc(this, 'DemoVPC', {
      maxAzs: 2,
      natGateways: 1, // Single NAT for demo (cost optimization)
      subnetConfiguration: [
        { name: 'public', subnetType: ec2.SubnetType.PUBLIC, cidrMask: 24 },
        { name: 'private', subnetType: ec2.SubnetType.PRIVATE_WITH_EGRESS, cidrMask: 24 },
        { name: 'isolated', subnetType: ec2.SubnetType.PRIVATE_ISOLATED, cidrMask: 24 },
      ],
    });

    // ========== Security Groups ==========
    const dbSecurityGroup = new ec2.SecurityGroup(this, 'DBSecurityGroup', {
      vpc: this.vpc,
      description: 'Security group for demo RDS PostgreSQL',
      allowAllOutbound: true,
    });

    const enclaveSecurityGroup = new ec2.SecurityGroup(this, 'EnclaveSecurityGroup', {
      vpc: this.vpc,
      description: 'Security group for demo Nitro enclave instance',
      allowAllOutbound: true,
    });

    const ecsSecurityGroup = new ec2.SecurityGroup(this, 'ECSSecurityGroup', {
      vpc: this.vpc,
      description: 'Security group for demo ECS Fargate service',
      allowAllOutbound: true,
    });

    const natsSecurityGroup = new ec2.SecurityGroup(this, 'DemoNATSSecurityGroup', {
      vpc: this.vpc,
      description: 'Security group for demo NATS server',
      allowAllOutbound: true,
    });

    // Allow PostgreSQL from enclave + ECS
    dbSecurityGroup.addIngressRule(
      enclaveSecurityGroup,
      ec2.Port.tcp(5432),
      'Allow PostgreSQL from demo enclave',
    );
    dbSecurityGroup.addIngressRule(
      ecsSecurityGroup,
      ec2.Port.tcp(5432),
      'Allow PostgreSQL from demo ECS service (Scenarios A, B)',
    );

    // Allow NATS port 4222 from enclave + ECS
    natsSecurityGroup.addIngressRule(
      enclaveSecurityGroup,
      ec2.Port.tcp(4222),
      'NATS from demo enclave',
    );
    natsSecurityGroup.addIngressRule(
      ecsSecurityGroup,
      ec2.Port.tcp(4222),
      'NATS from demo service',
    );

    // ========== RDS PostgreSQL ==========
    this.rdsInstance = new rds.DatabaseInstance(this, 'PatientDB', {
      engine: rds.DatabaseInstanceEngine.postgres({
        version: rds.PostgresEngineVersion.VER_15,
      }),
      instanceType: ec2.InstanceType.of(ec2.InstanceClass.T4G, ec2.InstanceSize.MICRO),
      vpc: this.vpc,
      vpcSubnets: { subnetType: ec2.SubnetType.PRIVATE_ISOLATED },
      databaseName: 'healthcorp',
      credentials: rds.Credentials.fromGeneratedSecret('healthcorp_admin'),
      allocatedStorage: 20,
      maxAllocatedStorage: 50,
      storageEncrypted: true,
      iamAuthentication: true, // Enable IAM token auth for Scenario B
      backupRetention: cdk.Duration.days(1), // Minimal for demo
      deletionProtection: false, // Allow easy teardown
      removalPolicy: cdk.RemovalPolicy.DESTROY,
      publiclyAccessible: false,
      securityGroups: [dbSecurityGroup],
    });

    // ========== orgAudit DynamoDB Table ==========
    this.auditTable = new dynamodb.Table(this, 'OrgAuditTable', {
      tableName: 'orgAudit',
      partitionKey: { name: 'org_vault_id', type: dynamodb.AttributeType.STRING },
      sortKey: { name: 'timestamp', type: dynamodb.AttributeType.NUMBER },
      billingMode: dynamodb.BillingMode.PAY_PER_REQUEST,
      timeToLiveAttribute: 'expires_at',
      removalPolicy: cdk.RemovalPolicy.DESTROY,
      pointInTimeRecoverySpecification: {
        pointInTimeRecoveryEnabled: true,
      },
    });
    // GSI: query by operator + timestamp
    this.auditTable.addGlobalSecondaryIndex({
      indexName: 'operator-index',
      partitionKey: { name: 'operator_email', type: dynamodb.AttributeType.STRING },
      sortKey: { name: 'timestamp', type: dynamodb.AttributeType.NUMBER },
    });
    // GSI: query by resource (e.g., MRN)
    this.auditTable.addGlobalSecondaryIndex({
      indexName: 'resource-index',
      partitionKey: { name: 'resource_id', type: dynamodb.AttributeType.STRING },
      sortKey: { name: 'timestamp', type: dynamodb.AttributeType.NUMBER },
    });
    // GSI: lookup by event ID
    this.auditTable.addGlobalSecondaryIndex({
      indexName: 'audit-id-index',
      partitionKey: { name: 'event_id', type: dynamodb.AttributeType.STRING },
    });

    // ========== Secrets ==========
    // vsock authentication secret for the demo enclave (mutual auth between parent and supervisor).
    // Generated by CDK as a 64-char hex string (32 bytes), fetched by deploy-org-enclave.sh during EIF build.
    this.vsockSecret = new secretsmanager.Secret(this, 'OrgVaultVsockSecret', {
      secretName: 'vettid/demo-org-vsock-secret',
      description: 'Vsock shared secret for demo org vault enclave (Phase B)',
      generateSecretString: {
        secretStringTemplate: '{}',
        generateStringKey: 'secret',
        excludePunctuation: true,
        includeSpace: false,
        passwordLength: 64,
      },
      removalPolicy: cdk.RemovalPolicy.DESTROY,
    });

    // NATS credentials secret for the demo service (populated by provision-nats.sh).
    // The ECS task fetches this on startup and uses it as the NATS .creds file.
    this.demoServiceNATSCreds = new secretsmanager.Secret(this, 'DemoServiceNATSCreds', {
      secretName: 'vettid/demo-healthcare-nats-creds',
      description: 'NATS credentials for demo service (populated by provision-nats.sh)',
      removalPolicy: cdk.RemovalPolicy.DESTROY,
    });

    // ========== Demo NATS Server (Phase A0) ==========
    // Separate t4g.micro instance running nats-server, isolated from production NATS.
    // Plain TCP within the demo VPC; E2EE handles application-layer security (Phase F).
    const natsRole = new iam.Role(this, 'DemoNATSInstanceRole', {
      assumedBy: new iam.ServicePrincipal('ec2.amazonaws.com'),
      managedPolicies: [
        iam.ManagedPolicy.fromAwsManagedPolicyName('AmazonSSMManagedInstanceCore'),
      ],
    });

    this.natsInstance = new ec2.Instance(this, 'DemoNATSInstance', {
      vpc: this.vpc,
      vpcSubnets: { subnetType: ec2.SubnetType.PRIVATE_WITH_EGRESS },
      instanceType: ec2.InstanceType.of(ec2.InstanceClass.T4G, ec2.InstanceSize.MICRO),
      machineImage: ec2.MachineImage.latestAmazonLinux2023({
        cpuType: ec2.AmazonLinuxCpuType.ARM_64,
      }),
      role: natsRole,
      securityGroup: natsSecurityGroup,
      userData: ec2.UserData.custom(`#!/bin/bash
set -e
dnf update -y
dnf install -y wget tar gzip

# Install nats-server (ARM64 for graviton)
NATS_VERSION="2.10.20"
cd /tmp
wget -q https://github.com/nats-io/nats-server/releases/download/v\${NATS_VERSION}/nats-server-v\${NATS_VERSION}-linux-arm64.tar.gz
tar xzf nats-server-v\${NATS_VERSION}-linux-arm64.tar.gz
mv nats-server-v\${NATS_VERSION}-linux-arm64/nats-server /usr/local/bin/
chmod +x /usr/local/bin/nats-server

# Create nats user and directories
useradd -r -s /sbin/nologin nats || true
mkdir -p /etc/nats /var/log/nats /var/lib/nats
chown -R nats:nats /etc/nats /var/log/nats /var/lib/nats

# Placeholder config — replaced by provision-nats.sh after deploy
cat > /etc/nats/nats-server.conf <<'NATSCFG'
host: 0.0.0.0
port: 4222
log_file: /var/log/nats/nats.log
# Resolver and accounts will be populated by scripts/provision-nats.sh
NATSCFG
chown nats:nats /etc/nats/nats-server.conf

# Systemd unit
cat > /etc/systemd/system/nats-server.service <<'UNIT'
[Unit]
Description=NATS Server
After=network.target

[Service]
Type=simple
User=nats
Group=nats
ExecStart=/usr/local/bin/nats-server -c /etc/nats/nats-server.conf
Restart=on-failure
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
systemctl enable nats-server
# Don't start until provision-nats.sh has populated real config
`),
    });

    // ========== Demo Nitro Enclave Instance ==========
    // Runs supervisor + org-vault-manager (separate from production user vault enclaves)
    const enclaveRole = new iam.Role(this, 'EnclaveInstanceRole', {
      assumedBy: new iam.ServicePrincipal('ec2.amazonaws.com'),
      managedPolicies: [
        iam.ManagedPolicy.fromAwsManagedPolicyName('AmazonSSMManagedInstanceCore'),
        iam.ManagedPolicy.fromAwsManagedPolicyName('CloudWatchAgentServerPolicy'),
      ],
    });
    // Allow writing audit events to DynamoDB
    this.auditTable.grantWriteData(enclaveRole);
    // Allow reading the vsock secret during EIF build
    this.vsockSecret.grantRead(enclaveRole);

    this.enclaveInstance = new ec2.Instance(this, 'OrgVaultEnclaveInstance', {
      vpc: this.vpc,
      vpcSubnets: { subnetType: ec2.SubnetType.PRIVATE_WITH_EGRESS },
      instanceType: ec2.InstanceType.of(ec2.InstanceClass.M5, ec2.InstanceSize.XLARGE), // Nitro-capable
      machineImage: ec2.MachineImage.latestAmazonLinux2023(),
      role: enclaveRole,
      securityGroup: enclaveSecurityGroup,
      blockDevices: [
        {
          deviceName: '/dev/xvda',
          volume: ec2.BlockDeviceVolume.ebs(30, {
            encrypted: true,
            volumeType: ec2.EbsDeviceVolumeType.GP3,
          }),
        },
      ],
      // User data: install Nitro enclave tools, Docker, write parent-config, and prepare for EIF deployment
      userData: ec2.UserData.custom(`#!/bin/bash
set -e
dnf update -y
dnf install -y aws-nitro-enclaves-cli aws-nitro-enclaves-cli-devel docker git
systemctl enable --now docker
systemctl enable --now nitro-enclaves-allocator.service
usermod -aG ne ec2-user
usermod -aG docker ec2-user
echo "ALLOCATED_MEMORY_MIB=4096" > /etc/nitro_enclaves/allocator.yaml
echo "ALLOCATED_CPU_COUNT=2" >> /etc/nitro_enclaves/allocator.yaml
systemctl restart nitro-enclaves-allocator.service

# Write parent process config so it can find the org audit DynamoDB table
mkdir -p /etc/vettid
cat > /etc/vettid/parent-config.yaml <<EOF
dynamodb:
  org_audit_table: ${this.auditTable.tableName}
  region: ${this.region}
nats:
  url: nats://${this.natsInstance.instancePrivateIp}:4222
  credentials_file: /etc/vettid/org-vault.creds
EOF

# The org vault EIF will be deployed via SSM after instance launch
# (see vettid-dev/enclave/scripts/deploy-org-enclave.sh)
`),
    });

    // ========== ECS Fargate: HealthCorp Demo Service ==========
    const cluster = new ecs.Cluster(this, 'DemoCluster', {
      vpc: this.vpc,
      containerInsightsV2: ecs.ContainerInsights.ENABLED,
    });

    // ECR repo for the demo service image (built and pushed by deploy script)
    const serviceRepo = new ecr.Repository(this, 'HealthcorpServiceRepo', {
      repositoryName: 'healthcorp-demo-service',
      removalPolicy: cdk.RemovalPolicy.DESTROY,
      emptyOnDelete: true,
      imageScanOnPush: true,
    });

    const taskRole = new iam.Role(this, 'DemoServiceTaskRole', {
      assumedBy: new iam.ServicePrincipal('ecs-tasks.amazonaws.com'),
    });
    // Scenario B: allow generating RDS IAM auth tokens
    taskRole.addToPolicy(new iam.PolicyStatement({
      actions: ['rds-db:connect'],
      resources: [`arn:aws:rds-db:${this.region}:${this.account}:dbuser:${this.rdsInstance.instanceResourceId}/healthcorp_iam`],
    }));
    // Allow reading audit events from DynamoDB
    this.auditTable.grantReadData(taskRole);
    // Scenario C: allow reading the demo service NATS credentials secret
    this.demoServiceNATSCreds.grantRead(taskRole);

    this.demoService = new ecsPatterns.ApplicationLoadBalancedFargateService(this, 'DemoService', {
      cluster,
      cpu: 256,
      memoryLimitMiB: 512,
      desiredCount: 1,
      taskImageOptions: {
        image: ecs.ContainerImage.fromEcrRepository(serviceRepo, 'latest'),
        containerPort: 8080,
        taskRole,
        environment: {
          DB_HOST: this.rdsInstance.instanceEndpoint.hostname,
          DB_PORT: '5432',
          DB_NAME: 'healthcorp',
          IAM_USER: 'healthcorp_iam',
          AWS_REGION: this.region,
          NATS_URL: `nats://${this.natsInstance.instancePrivateIp}:4222`,
          NATS_CREDS_SECRET_ARN: this.demoServiceNATSCreds.secretArn,
          ORG_VAULT_ID: 'healthcorp-demo',
        },
        logDriver: ecs.LogDrivers.awsLogs({
          streamPrefix: 'healthcorp-demo',
          logRetention: logs.RetentionDays.ONE_WEEK,
        }),
      },
      publicLoadBalancer: true,
      securityGroups: [ecsSecurityGroup],
      taskSubnets: { subnetType: ec2.SubnetType.PRIVATE_WITH_EGRESS },
    });
    this.demoService.targetGroup.configureHealthCheck({
      path: '/health',
      healthyHttpCodes: '200',
    });

    // ========== Build staging bucket (for org vault EIF source) ==========
    const stagingBucket = new s3.Bucket(this, 'DemoBuildStagingBucket', {
      bucketName: `vettid-demo-build-staging-${this.account}`,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      removalPolicy: cdk.RemovalPolicy.DESTROY,
      autoDeleteObjects: true,
      lifecycleRules: [{ expiration: cdk.Duration.days(7) }],
    });
    stagingBucket.grantRead(enclaveRole);

    // ========== Frontend: S3 + CloudFront ==========
    this.frontendBucket = new s3.Bucket(this, 'DemoFrontendBucket', {
      bucketName: `vettid-demo-healthcare-${this.account}`,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      encryption: s3.BucketEncryption.S3_MANAGED,
      removalPolicy: cdk.RemovalPolicy.DESTROY,
      autoDeleteObjects: true,
    });

    this.distribution = new cloudfront.Distribution(this, 'DemoDistribution', {
      defaultBehavior: {
        origin: origins.S3BucketOrigin.withOriginAccessControl(this.frontendBucket),
        viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
        cachePolicy: cloudfront.CachePolicy.CACHING_OPTIMIZED,
      },
      additionalBehaviors: {
        '/api/*': {
          origin: new origins.LoadBalancerV2Origin(this.demoService.loadBalancer, {
            protocolPolicy: cloudfront.OriginProtocolPolicy.HTTP_ONLY,
          }),
          viewerProtocolPolicy: cloudfront.ViewerProtocolPolicy.REDIRECT_TO_HTTPS,
          cachePolicy: cloudfront.CachePolicy.CACHING_DISABLED,
          allowedMethods: cloudfront.AllowedMethods.ALLOW_ALL,
          originRequestPolicy: cloudfront.OriginRequestPolicy.ALL_VIEWER,
        },
      },
      defaultRootObject: 'index.html',
      errorResponses: [
        { httpStatus: 404, responseHttpStatus: 200, responsePagePath: '/index.html' },
      ],
    });

    // ========== Outputs ==========
    new cdk.CfnOutput(this, 'RDSEndpoint', {
      value: this.rdsInstance.instanceEndpoint.hostname,
      description: 'RDS PostgreSQL endpoint',
    });
    new cdk.CfnOutput(this, 'RDSResourceId', {
      value: this.rdsInstance.instanceResourceId || 'pending',
      description: 'RDS resource ID for IAM auth',
    });
    new cdk.CfnOutput(this, 'AuditTableName', {
      value: this.auditTable.tableName,
    });
    new cdk.CfnOutput(this, 'EnclaveInstanceId', {
      value: this.enclaveInstance.instanceId,
      description: 'Demo Nitro enclave instance ID',
    });
    new cdk.CfnOutput(this, 'NATSInstanceId', {
      value: this.natsInstance.instanceId,
      description: 'Demo NATS server instance ID',
    });
    new cdk.CfnOutput(this, 'NATSInstancePrivateIP', {
      value: this.natsInstance.instancePrivateIp,
      description: 'Demo NATS server private IP',
    });
    new cdk.CfnOutput(this, 'VsockSecretArn', {
      value: this.vsockSecret.secretArn,
      description: 'Vsock secret ARN (used by deploy-org-enclave.sh)',
    });
    new cdk.CfnOutput(this, 'DemoServiceNATSCredsArn', {
      value: this.demoServiceNATSCreds.secretArn,
      description: 'Demo service NATS creds secret ARN',
    });
    new cdk.CfnOutput(this, 'BuildStagingBucket', {
      value: stagingBucket.bucketName,
      description: 'S3 bucket for staging org vault enclave source code',
    });
    new cdk.CfnOutput(this, 'ServiceRepoUri', {
      value: serviceRepo.repositoryUri,
      description: 'ECR URI for healthcorp-demo-service image',
    });
    new cdk.CfnOutput(this, 'ServiceURL', {
      value: this.demoService.loadBalancer.loadBalancerDnsName,
      description: 'Demo service ALB DNS',
    });
    new cdk.CfnOutput(this, 'FrontendBucket', {
      value: this.frontendBucket.bucketName,
    });
    new cdk.CfnOutput(this, 'DemoURL', {
      value: `https://${this.distribution.distributionDomainName}/`,
      description: 'Demo CloudFront URL',
    });
  }
}
