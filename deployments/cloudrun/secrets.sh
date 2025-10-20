#!/bin/bash
set -e

# RelayX Cloud Run Secrets Setup Script
# Usage: ./secrets.sh [project-id]

PROJECT_ID=${1:-$(gcloud config get-value project)}

if [ -z "$PROJECT_ID" ]; then
    echo "❌ Project ID not found. Please set it or run: gcloud config set project YOUR_PROJECT"
    exit 1
fi

echo "🔐 Setting up RelayX secrets in project: $PROJECT_ID"
echo ""

# Function to create or update a secret
create_or_update_secret() {
    local secret_name=$1
    local description=$2
    local example_value=$3
    
    echo "📝 Setting up secret: $secret_name"
    
    if gcloud secrets describe "$secret_name" --project="$PROJECT_ID" >/dev/null 2>&1; then
        echo "   Secret already exists. To update:"
        echo "   echo 'your-new-value' | gcloud secrets versions add $secret_name --data-file=-"
    else
        echo "   Creating new secret..."
        echo "   Description: $description"
        
        # Prompt for the secret value
        echo -n "   Enter value (or press Enter for example): "
        read -s secret_value
        echo
        
        if [ -z "$secret_value" ]; then
            secret_value="$example_value"
            echo "   Using example value (CHANGE THIS IN PRODUCTION!)"
        fi
        
        # Create the secret
        echo "$secret_value" | gcloud secrets create "$secret_name" \
            --data-file=- \
            --project="$PROJECT_ID"
        
        echo "   ✅ Secret created"
    fi
    echo ""
}

# Enable required APIs
echo "🔧 Enabling required APIs..."
gcloud services enable secretmanager.googleapis.com --project="$PROJECT_ID"
gcloud services enable run.googleapis.com --project="$PROJECT_ID"
gcloud services enable sqladmin.googleapis.com --project="$PROJECT_ID"
gcloud services enable redis.googleapis.com --project="$PROJECT_ID"
echo "✅ APIs enabled"
echo ""

# Create secrets
create_or_update_secret \
    "relayx-database-url" \
    "PostgreSQL connection URL for RelayX" \
    "postgres://relayx_user:CHANGE_ME_PASSWORD@127.0.0.1:5432/relayx_prod?sslmode=require"

create_or_update_secret \
    "relayx-redis-url" \
    "Redis connection URL for RelayX caching and rate limiting" \
    "redis://10.0.0.3:6379/0"

create_or_update_secret \
    "relayx-api-key-secret" \
    "Secret key for signing and validating API keys (MUST be strong)" \
    "$(openssl rand -base64 32)"

create_or_update_secret \
    "relayx-webhook-secret" \
    "Secret key for signing webhook payloads (MUST be strong)" \
    "$(openssl rand -base64 32)"

# Set up IAM permissions for Cloud Run services
echo "🔒 Setting up IAM permissions..."

# Create service accounts for each service
SERVICE_ACCOUNTS=(
    "relayx-api"
    "relayx-scheduler" 
    "relayx-delivery"
    "relayx-websocket"
)

for sa in "${SERVICE_ACCOUNTS[@]}"; do
    SA_EMAIL="${sa}@${PROJECT_ID}.iam.gserviceaccount.com"
    
    echo "   Creating service account: $sa"
    if ! gcloud iam service-accounts describe "$SA_EMAIL" --project="$PROJECT_ID" >/dev/null 2>&1; then
        gcloud iam service-accounts create "$sa" \
            --display-name="RelayX $sa Service" \
            --description="Service account for RelayX $sa component" \
            --project="$PROJECT_ID"
    else
        echo "   Service account already exists: $sa"
    fi
    
    # Grant access to secrets
    echo "   Granting secret access to: $sa"
    gcloud secrets add-iam-policy-binding relayx-database-url \
        --member="serviceAccount:$SA_EMAIL" \
        --role="roles/secretmanager.secretAccessor" \
        --project="$PROJECT_ID" >/dev/null
    
    gcloud secrets add-iam-policy-binding relayx-redis-url \
        --member="serviceAccount:$SA_EMAIL" \
        --role="roles/secretmanager.secretAccessor" \
        --project="$PROJECT_ID" >/dev/null
    
    gcloud secrets add-iam-policy-binding relayx-api-key-secret \
        --member="serviceAccount:$SA_EMAIL" \
        --role="roles/secretmanager.secretAccessor" \
        --project="$PROJECT_ID" >/dev/null
    
    gcloud secrets add-iam-policy-binding relayx-webhook-secret \
        --member="serviceAccount:$SA_EMAIL" \
        --role="roles/secretmanager.secretAccessor" \
        --project="$PROJECT_ID" >/dev/null
done

# Grant Cloud Trace and Cloud Monitoring permissions
echo "   Granting observability permissions..."
for sa in "${SERVICE_ACCOUNTS[@]}"; do
    SA_EMAIL="${sa}@${PROJECT_ID}.iam.gserviceaccount.com"
    
    gcloud projects add-iam-policy-binding "$PROJECT_ID" \
        --member="serviceAccount:$SA_EMAIL" \
        --role="roles/cloudtrace.agent" >/dev/null
    
    gcloud projects add-iam-policy-binding "$PROJECT_ID" \
        --member="serviceAccount:$SA_EMAIL" \
        --role="roles/monitoring.metricWriter" >/dev/null
done

echo "✅ IAM permissions configured"
echo ""

echo "🎉 Secrets setup complete!"
echo ""
echo "📋 Created secrets:"
echo "   - relayx-database-url"
echo "   - relayx-redis-url" 
echo "   - relayx-api-key-secret"
echo "   - relayx-webhook-secret"
echo ""
echo "📋 Created service accounts:"
for sa in "${SERVICE_ACCOUNTS[@]}"; do
    echo "   - ${sa}@${PROJECT_ID}.iam.gserviceaccount.com"
done
echo ""
echo "⚠️  IMPORTANT NEXT STEPS:"
echo "1. Update secret values with your actual database and Redis URLs"
echo "2. Ensure your database and Redis instances are accessible from Cloud Run"
echo "3. Set up Cloud SQL Proxy or configure private networking"
echo "4. Review and rotate the generated secrets if needed"
echo ""
echo "Example commands to update secrets:"
echo "echo 'postgres://user:pass@host:port/db' | gcloud secrets versions add relayx-database-url --data-file=-"
echo "echo 'redis://host:port/0' | gcloud secrets versions add relayx-redis-url --data-file=-"