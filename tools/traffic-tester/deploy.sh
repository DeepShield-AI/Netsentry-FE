#!/bin/bash
# Deploy Traffic Tester to research host
set -e

REMOTE="root@8.130.40.199"
DEPLOY_DIR="/opt/traffic-tester"
SERVICE_NAME="traffic-tester"

echo "=== Deploying Traffic Tester to $REMOTE ==="

# 1. Create remote directory
ssh $REMOTE "mkdir -p $DEPLOY_DIR/generators $DEPLOY_DIR/templates $DEPLOY_DIR/static"

# 2. Copy files
scp app.py $REMOTE:$DEPLOY_DIR/
scp requirements.txt $REMOTE:$DEPLOY_DIR/
scp generators/__init__.py $REMOTE:$DEPLOY_DIR/generators/
scp generators/l2.py $REMOTE:$DEPLOY_DIR/generators/
scp generators/l3.py $REMOTE:$DEPLOY_DIR/generators/
scp templates/index.html $REMOTE:$DEPLOY_DIR/templates/
scp README.md $REMOTE:$DEPLOY_DIR/

# 3. Install dependencies
ssh $REMOTE "cd $DEPLOY_DIR && pip3 install -r requirements.txt"

# 4. Create systemd service
ssh $REMOTE "cat > /etc/systemd/system/${SERVICE_NAME}.service << 'EOF'
[Unit]
Description=SiteGuard Traffic Tester
After=network.target

[Service]
Type=simple
WorkingDirectory=/opt/traffic-tester
ExecStart=/usr/bin/python3 /opt/traffic-tester/app.py --port 8900 --iface eth0
Restart=always
RestartSec=3
Environment=PYTHONUNBUFFERED=1

[Install]
WantedBy=multi-user.target
EOF"

# 5. Enable and start service
ssh $REMOTE "systemctl daemon-reload && systemctl enable $SERVICE_NAME && systemctl restart $SERVICE_NAME"

# 6. Verify
sleep 2
ssh $REMOTE "systemctl status $SERVICE_NAME --no-pager -l | head -15"
echo ""
echo "=== Deployed! Access at http://8.130.40.199:8900 ==="
