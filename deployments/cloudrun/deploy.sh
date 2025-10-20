#!/bin/bash
set -e

# RelayX Cloud Run Deployment Script
# Usage: ./deploy.sh [environment] [project-id]

ENVIRONMENT=${1:-production}
PROJECT_ID=${2:-$(gcloud config get-value project)}
REGION=${REGION:-us-central1}
IMAGE_TAG=${IMAGE_TAG:-latest}

if [ -z "$PROJECT_ID" ]; then
    echo "❌ Project ID not found. Please set it or run: gcloud config set project YOUR_PROJECT"
    exit 1
fi

echo "🚀 Deploying RelayX to Cloud Run"
echo "Environment: $ENVIRONMENT"
echo "Project: $PROJECT_ID"
echo "Region: $REGION"
echo "Image Tag: $IMAGE_TAG"
echo ""

# Function to replace PROJECT_ID in YAML files
replace_project_id() {
    local file=$1
    sed "s/PROJECT_ID/$PROJECT_ID/g" "$file" > "${file}.tmp"
    mv "${file}.tmp" "$file"
}

# Function to deploy a service
deploy_service() {
    local service_name=$1
    local config_file="deployments/cloudrun/${service_name}.yaml"
    
    echo "📦 Deploying $service_name..."
    
    # Replace PROJECT_ID in the config file
    cp "$config_file" "${config_file}.deploy"
    replace_project_id "${config_file}.deploy"
    
    # Update image tag if specified
    if [ "$IMAGE_TAG" != "latest" ]; then
        sed -i "s/:latest/:$IMAGE_TAG/g" "${config_file}.deploy"
    fi
    
    # Deploy to Cloud Run
    gcloud run services replace "${config_file}.deploy" \
        --region="$REGION" \
        --project="$PROJECT_ID"
    
    # Clean up temp file
    rm "${config_file}.deploy"
    
    echo "✅ $service_name deployed successfully"
}

# Check if gcloud is authenticated
if ! gcloud auth list --filter=status:ACTIVE --format="value(account)" | grep -q .; then
    echo "❌ Not authenticated with gcloud. Please run: gcloud auth login"
    exit 1
fi

# Check if required secrets exist
echo "🔍 Checking required secrets..."
REQUIRED_SECRETS=(
    "relayx-database-url"
    "relayx-redis-url"
    "relayx-api-key-secret"
    "relayx-webhook-secret"
)

for secret in "${REQUIRED_SECRETS[@]}"; do
    if ! gcloud secrets describe "$secret" --project="$PROJECT_ID" >/dev/null 2>&1; then
        echo "❌ Required secret '$secret' not found. Please create it first."
        echo "Example: gcloud secrets create $secret --data-file=- <<< 'your-secret-value'"
        exit 1
    fi
done

echo "✅ All required secrets found"

# Check if the Docker image exists
echo "🔍 Checking if Docker image exists..."
if ! gcloud container images describe "gcr.io/$PROJECT_ID/relayx:$IMAGE_TAG" >/dev/null 2>&1; then
    echo "❌ Docker image gcr.io/$PROJECT_ID/relayx:$IMAGE_TAG not found"
    echo "Please build and push the image first:"
    echo "  gcloud builds submit --tag gcr.io/$PROJECT_ID/relayx:$IMAGE_TAG"
    exit 1
fi

echo "✅ Docker image found"

# Deploy services
echo "🚀 Starting deployment..."

# Deploy API service first (it needs to be available for health checks)
deploy_service "api"

# Deploy other services in parallel for faster deployment
echo "📦 Deploying other services in parallel..."
deploy_service "scheduler" &
SCHEDULER_PID=$!

deploy_service "delivery" &
DELIVERY_PID=$!

deploy_service "websocket" &
WEBSOCKET_PID=$!

# Wait for all background deployments
wait $SCHEDULER_PID
wait $DELIVERY_PID  
wait $WEBSOCKET_PID

echo ""
echo "🎉 All services deployed successfully!"

# Get service URLs
echo "📋 Service URLs:"
API_URL=$(gcloud run services describe relayx-api --region="$REGION" --project="$PROJECT_ID" --format="value(status.url)")
WS_URL=$(gcloud run services describe relayx-websocket --region="$REGION" --project="$PROJECT_ID" --format="value(status.url)")

echo "  API:       $API_URL"
echo "  Admin:     $API_URL (port 8081 - internal only)"
echo "  WebSocket: $WS_URL"
echo ""

# Run health checks
echo "🔍 Running health checks..."
sleep 10

if curl -f "$API_URL/health" >/dev/null 2>&1; then
    echo "✅ API service health check passed"
else
    echo "❌ API service health check failed"
    exit 1
fi

if curl -f "$WS_URL/health" >/dev/null 2>&1; then
    echo "✅ WebSocket service health check passed"
else
    echo "❌ WebSocket service health check failed"
    exit 1
fi

echo ""
echo "🎯 Deployment complete! RelayX is now running in production."
echo ""
echo "Next steps:"
echo "1. Create your first tenant: gcloud run jobs execute create-tenant --region=$REGION"
echo "2. Generate API keys for your applications"
echo "3. Configure your applications to use: $API_URL"
echo "4. Set up monitoring and alerting"
echo ""
echo "📊 Monitor your deployment:"
echo "  Logs:     gcloud logging read 'resource.type=cloud_run_revision'"
echo "  Metrics:  https://console.cloud.google.com/run?project=$PROJECT_ID"
echo "  Traces:   https://console.cloud.google.com/traces?project=$PROJECT_ID"