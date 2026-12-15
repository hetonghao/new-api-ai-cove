-- All three budgets must admit the same attempt before any of them is charged.
local clock = redis.call('TIME')
local now = clock[1] * 1000 + math.floor(clock[2] / 1000)
local cost = tonumber(ARGV[1])
local org = KEYS[1]
if ARGV[2] ~= '' then
    org = ARGV[2]
    redis.call('SET', KEYS[1] .. ':org', org, 'EX', 600)
elseif KEYS[1] == KEYS[2] then
    org = redis.call('GET', KEYS[1] .. ':org') or org
end
local project = KEYS[3]
local wait = 0
local pending = {}
for i, key in ipairs({org .. ':rpm', org .. ':tpm', project .. ':tpm'}) do
    local state = redis.call('HMGET', key, 'limit', 'left', 'at', 'reset')
    local limit, left = tonumber(state[1]), tonumber(state[2])
    if limit then
        local elapsed = math.max(0, now - tonumber(state[3]))
        left = math.min(limit, left + elapsed * limit / 60000)
        if tonumber(state[4]) and now >= tonumber(state[4]) then left = limit end
    end
    if cost == 0 then
        local index = i * 3 + 1
        local cap, available, reset = tonumber(ARGV[index]), tonumber(ARGV[index+1]), tonumber(ARGV[index+2])
        if cap > 0 then
            if limit == cap then available = math.min(available, left) end
            redis.call('HSET', key, 'limit', cap, 'left', available, 'at', now)
            redis.call('HDEL', key, 'reset')
            if reset > 0 then redis.call('HSET', key, 'reset', now + reset) end
            redis.call('EXPIRE', key, 300)
        end
    elseif limit then
        local requested = i == 1 and 1 or cost
        if requested > limit then return -1 end
        local target = math.min(limit, requested + math.floor(limit / 10))
        if left < target then
            local delay = math.ceil((target - left) * 60000 / limit)
            if tonumber(state[4]) then delay = math.min(delay, tonumber(state[4]) - now) end
            wait = math.max(wait, delay)
        end
        pending[key] = left - requested
    end
end
local cooldown = org .. ':cooldown'
if cost == 0 then
    if ARGV[13] == 'project' then cooldown = project .. ':cooldown' end
    local delay = tonumber(ARGV[3])
    if delay > 0 and now + delay > tonumber(redis.call('GET', cooldown) or 0) then
        redis.call('SET', cooldown, now + delay, 'PX', delay)
    end
    return 0
end
local blocks = redis.call('MGET', cooldown, project .. ':cooldown')
wait = math.max(wait, tonumber(blocks[1] or 0) - now, tonumber(blocks[2] or 0) - now)
if wait == 0 and ARGV[3] ~= 'probe' then
    for key, left in pairs(pending) do
        redis.call('HSET', key, 'left', left, 'at', now)
        redis.call('HDEL', key, 'reset')
    end
end
return wait
