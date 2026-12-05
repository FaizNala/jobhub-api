-- PostgreSQL initialization script for jobhub-api
-- Run automatically on container startup

-- Create extensions
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS vector;

-- Create database if not exists
SELECT 'CREATE DATABASE jobhub'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'jobhub')\gexec
